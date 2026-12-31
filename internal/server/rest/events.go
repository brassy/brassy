package rest

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/brassy/brassy/internal/auth"
	"github.com/brassy/brassy/internal/events"
	"github.com/brassy/brassy/internal/player/browser"
)

type wsMessage struct {
	Type    string          `json:"type"`
	Devices []string        `json:"devices,omitempty"`
	Data    json.RawMessage `json:"data,omitempty"`
}

// events serves the WebSocket event stream. Query parameters:
//
//	client=<id>  stable id of this browser (stored in localStorage)
//	player=1     this tab plays audio as the "browser:<id>" player
//	name=<text>  display name for the browser player
//
//nolint:gocognit,funlen // a dispatch with one branch per command or object kind; split up it reads worse
func (a *API) events(w http.ResponseWriter, r *http.Request) {
	// websocket.Accept refuses an Origin whose host differs from the request's Host, which is the
	// upgrade's cross-origin check: http.CrossOriginProtection lets every GET through. With logins
	// off, localhost origins on any port are let in as before; with logins on they are not, since
	// any page served from localhost could otherwise use the browser's session cookie.
	var opts websocket.AcceptOptions
	if a.Auth == nil {
		opts.OriginPatterns = []string{"localhost:*", "127.0.0.1:*", "[::1]:*"}
	}
	conn, err := websocket.Accept(w, r, &opts)
	if err != nil {
		return
	}
	defer func() { _ = conn.CloseNow() }()
	conn.SetReadLimit(64 << 10)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	sub := a.Bus.Subscribe(256)
	defer sub.Close()
	var subMu sync.Mutex
	subscribed := map[string]bool{"*": true}
	sub.SetFilter(func(e events.Event) bool {
		if e.Device == "" {
			return true
		}
		subMu.Lock()
		defer subMu.Unlock()
		return subscribed["*"] || subscribed[e.Device]
	})

	var writeMu sync.Mutex
	write := func(v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		wctx, wcancel := context.WithTimeout(ctx, 10*time.Second)
		defer wcancel()
		return conn.Write(wctx, websocket.MessageText, b)
	}

	// Browser player hosted by this connection.
	var player *browser.Player
	q := r.URL.Query()
	clientID := q.Get("client")
	if q.Get("player") == "1" && browser.ValidClientID(clientID) && a.Playback != nil {
		player = browser.New(clientID, q.Get("name"), func(c browser.Command) error {
			return write(events.Event{Type: events.BrowserCommand, Data: c, TS: time.Now().Unix()})
		})
		defer player.Close() // also when the stream ends before the player is online
	}

	// endIfRevoked closes the stream if the login it was opened with is gone, and reports whether
	// it did. The player goes offline first, because Close waits for the client to answer.
	endIfRevoked := func() bool { return false }
	var revoked <-chan struct{}
	if p, ok := principalFrom(ctx); ok {
		var stopWatch func()
		revoked, stopWatch = a.Auth.Service.WatchRevoked()
		defer stopWatch()
		endIfRevoked = func() bool {
			err := p.check(ctx)
			if !errors.Is(err, auth.ErrNotFound) {
				if err != nil && ctx.Err() == nil {
					a.Log.Warn().Err(err).Msg("event stream: check login")
				}
				return false
			}
			if player != nil {
				_ = player.Close()
				a.Playback.Registry().Offline(player.ID(), player)
			}
			_ = conn.Close(websocket.StatusPolicyViolation, "login revoked")
			return true
		}
	}
	if endIfRevoked() {
		return
	}

	hello := map[string]any{"version": a.Version, "clientId": clientID}
	if a.Playback != nil {
		hello["devices"] = a.Playback.Registry().List()
		hello["sessions"] = a.Playback.Snapshots()
	}
	if player != nil {
		hello["playerId"] = player.ID()
	}
	if err := write(events.Event{Type: "hello", Data: hello, TS: time.Now().Unix()}); err != nil {
		return
	}
	if player != nil {
		reg := a.Playback.Registry()
		if err := reg.Ensure(ctx, player.Info()); err == nil {
			reg.Online(a.background(), player)
			defer reg.Offline(player.ID(), player)
			defer player.Close()
		}
	}

	// Reader: client messages.
	go func() {
		defer cancel()
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var m wsMessage
			if json.Unmarshal(data, &m) != nil {
				continue
			}
			switch m.Type {
			case "subscribe":
				subMu.Lock()
				subscribed = map[string]bool{}
				for _, d := range m.Devices {
					subscribed[d] = true
				}
				subMu.Unlock()
			case "browser.status":
				if player != nil {
					var st browser.Status
					if json.Unmarshal(m.Data, &st) == nil {
						player.Report(st)
					}
				}
			case "ping":
				_ = write(map[string]any{"type": "pong", "ts": time.Now().Unix()})
			}
		}
	}()

	// Writer: bus events, plus a keepalive ping.
	keepalive := time.NewTicker(cmp.Or(a.keepalive, 30*time.Second))
	defer keepalive.Stop()
	evc := make(chan events.Event)
	go func() {
		for {
			e, err := sub.Next(ctx)
			if err != nil {
				return
			}
			select {
			case evc <- e:
			case <-ctx.Done():
				return
			}
		}
	}()
	for {
		// Checked first, so a slow client cannot get more events once its login is gone.
		select {
		case <-revoked:
			if endIfRevoked() {
				return
			}
		default:
		}
		select {
		case <-ctx.Done():
			conn.Close(websocket.StatusNormalClosure, "")
			return
		case <-revoked:
			if endIfRevoked() {
				return
			}
		case <-keepalive.C:
			if endIfRevoked() {
				return
			}
			pctx, pcancel := context.WithTimeout(ctx, 10*time.Second)
			err := conn.Ping(pctx)
			pcancel()
			if err != nil {
				return
			}
		case e := <-evc:
			if err := write(e); err != nil {
				return
			}
		}
	}
}
