package soloist

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/rs/zerolog/log"
)

const (
	// dialTimeout bounds the WebSocket handshake; the connection itself lives as long as ctx.
	dialTimeout = 5 * time.Second
	// readLimit is the largest frame accepted. A queue_changed for a long queue can exceed
	// the library's 32 KiB default.
	readLimit = 1 << 20
	// queueLimit is how many upcoming entries get_queue asks for: as many as Soloist pushes in
	// a queue_changed, so the list doesn't shrink at the first change.
	queueLimit = 10
)

// Client is one WebSocket connection to Soloist. It keeps a snapshot of what Soloist reported.
type Client struct {
	conn *websocket.Conn
	ctx  context.Context
	now  func() time.Time

	mu    sync.Mutex
	state state
	// volumeSeen, when set, gets each volume Soloist reports.
	volumeSeen func(int)

	done chan struct{}
	err  error
}

// Dial connects to Soloist at addr (host:port) and asks for its auth and playback state, and for
// the queue once Soloist reports a sign-in. The connection stays open until ctx is cancelled,
// which closes it cleanly, or until Soloist closes it; Done tells when either happened.
func Dial(ctx context.Context, addr string) (*Client, error) {
	return dial(ctx, addr, time.Now)
}

func dial(ctx context.Context, addr string, now func() time.Time) (*Client, error) {
	if addr == "" {
		return nil, errors.New("soloist: no address")
	}
	if strings.Contains(addr, "://") {
		return nil, fmt.Errorf("soloist: address %q must be host:port", addr)
	}
	dctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	conn, resp, err := websocket.Dial(dctx, "ws://"+addr, nil)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		return nil, fmt.Errorf("soloist: dial %s: %w", addr, err)
	}
	conn.SetReadLimit(readLimit)

	c := &Client{conn: conn, ctx: ctx, now: now, done: make(chan struct{})}
	// Only the sign-in state: Soloist refuses get_state until it is signed in, which a just
	// launched one may not be yet. The sign-in asks for the rest.
	if err := c.Send(ctx, Command{Name: CmdGetAuthState}); err != nil {
		_ = conn.CloseNow()
		return nil, err
	}
	go c.readLoop()
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close(websocket.StatusNormalClosure, "")
		case <-c.done:
		}
	}()
	return c, nil
}

// Send writes one command. Soloist answers asynchronously, with a command_result or an error
// event and then with state events.
func (c *Client) Send(ctx context.Context, cmd Command) error {
	data, err := json.Marshal(cmd)
	if err != nil {
		return err
	}
	if err := c.conn.Write(ctx, websocket.MessageText, data); err != nil {
		return fmt.Errorf("soloist: send %s: %w", cmd.Name, err)
	}
	return nil
}

// Snapshot returns what Soloist last reported, with the position advanced to now.
func (c *Client) Snapshot() Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state.snapshot(c.now())
}

// setFormat records the format of the stream Soloist opened at at.
func (c *Client) setFormat(f Format, at time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.state.setFormat(f, at)
}

// format returns the format of the stream Soloist opened and when it was logged; nil when
// unknown.
func (c *Client) format() (*Format, time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	f := c.state.snap.Format
	if f != nil {
		cp := *f
		f = &cp
	}
	return f, c.state.formatAt
}

// Done is closed once the connection is closed.
func (c *Client) Done() <-chan struct{} {
	return c.done
}

// Err says why the connection closed: nil after ctx was cancelled, the read error otherwise.
// It is valid once Done is closed.
func (c *Client) Err() error {
	<-c.done
	return c.err
}

func (c *Client) readLoop() {
	defer close(c.done)
	for {
		// The read is not bound to c.ctx: cancelling ctx closes the connection with a close
		// handshake, which ends this read.
		_, data, err := c.conn.Read(context.Background())
		if err != nil {
			if c.ctx.Err() == nil {
				c.err = fmt.Errorf("soloist: connection closed: %w", err)
			}
			return
		}
		c.handle(data)
	}
}

func (c *Client) handle(data []byte) {
	e, err := decodeEvent(data)
	if err != nil {
		log.Debug().Err(err).Msg("soloist: ignoring frame")
		return
	}
	switch e.Type {
	case EvPlaybackState, EvTrackChanged, EvQueueChanged, EvContextChanged:
		log.Debug().RawJSON("frame", e.Raw).Str("type", e.Type).Msg("soloist: frame")
	}
	switch e.Type {
	case EvAuthState, EvDeviceChanged, EvPlaybackState, EvTrackChanged, EvPlaybackChanged,
		EvVolumeChanged, EvOptionsChanged, EvPositionSync, EvQueueChanged, EvContextChanged:
		c.mu.Lock()
		wasIn := c.state.snap.LoggedIn
		c.state.apply(e, c.now())
		loggedIn := !wasIn && c.state.snap.LoggedIn
		seen := c.volumeSeen
		c.mu.Unlock()
		if loggedIn {
			c.askForState()
		}
		if e.Volume != nil && seen != nil && (e.Type == EvVolumeChanged || e.Type == EvPlaybackState) {
			seen(volume(*e.Volume))
		}
	case EvCommandResult:
	case EvError:
		log.Warn().Str("reason", e.Message).Msg("soloist: command refused")
	default:
		log.Debug().RawJSON("frame", e.Raw).Msg("soloist: ignoring unknown event")
	}
}

// onVolume sets f to get each volume Soloist reports from now on.
func (c *Client) onVolume(f func(int)) {
	c.mu.Lock()
	c.volumeSeen = f
	c.mu.Unlock()
}

// askForState asks for the playback state and the queue once Soloist reports a sign-in, which
// both commands need, so the snapshot has them before they first change.
func (c *Client) askForState() {
	for _, cmd := range []Command{{Name: CmdGetState}, {Name: CmdGetQueue, Limit: new(queueLimit)}} {
		if err := c.Send(c.ctx, cmd); err != nil {
			log.Debug().Err(err).Str("command", cmd.Name).Msg("soloist: asking for the state")
			return
		}
	}
}
