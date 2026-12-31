// Package browser implements the "browser" virtual player: the web UI's own
// <audio> element, driven over the WebSocket event stream.
package browser

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/brassy/brassy/internal/playback"
)

// IDPrefix prefixes the device id of browser players.
const IDPrefix = "browser:"

// Command is sent to the browser as a "browser.command" event.
type Command struct {
	Cmd        string `json:"cmd"` // load | play | pause | stop | seek | volume
	URL        string `json:"url,omitempty"`
	MIME       string `json:"mime,omitempty"`
	Autoplay   bool   `json:"autoplay,omitempty"`
	PositionMS int64  `json:"positionMs,omitempty"`
	Volume     *int   `json:"volume,omitempty"`
	Muted      *bool  `json:"muted,omitempty"`
	Title      string `json:"title,omitempty"`
	Artist     string `json:"artist,omitempty"`
	Album      string `json:"album,omitempty"`
	ArtURL     string `json:"artUrl,omitempty"`
	// Gain is the track's ReplayGain factor (linear), or 0 for none.
	Gain float64 `json:"gain,omitempty"`
}

// Status is reported by the browser in "browser.status" messages.
type Status struct {
	State      string `json:"state"` // playing | paused | stopped | loading
	URL        string `json:"url"`
	PositionMS int64  `json:"positionMs"`
	DurationMS int64  `json:"durationMs"`
	Volume     int    `json:"volume"`
	Muted      bool   `json:"muted"`
	Ended      bool   `json:"ended"`
	Error      string `json:"error,omitempty"`
}

// ErrDisconnected is returned when no browser tab is attached.
var ErrDisconnected = errors.New("browser is not connected")

// maxQueued limits the statuses waiting for a busy session.
const maxQueued = 256

// Player is a browser tab acting as a player.
type Player struct {
	id     string
	name   string
	send   func(Command) error
	status chan playback.PlayerStatus // written and closed by forward only
	done   chan struct{}              // closed by Close

	mu     sync.Mutex
	queue  []playback.PlayerStatus // reported, not yet taken by forward
	wake   *sync.Cond              // on mu: queue or closed changed
	closed bool
}

// New creates a browser player, which the caller must Close. send delivers a command to the tab.
func New(clientID, name string, send func(Command) error) *Player {
	if name == "" {
		name = "Web browser"
	}
	p := &Player{
		id: IDPrefix + clientID, name: name, send: send,
		status: make(chan playback.PlayerStatus), done: make(chan struct{}),
	}
	p.wake = sync.NewCond(&p.mu)
	go p.forward()
	return p
}

// ValidClientID reports whether id is acceptable as a client id.
func ValidClientID(id string) bool {
	if len(id) < 4 || len(id) > 64 {
		return false
	}
	return strings.IndexFunc(id, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '-' && r != '_'
	}) < 0
}

func (p *Player) ID() string { return p.id }

func (p *Player) Info() playback.PlayerInfo {
	return playback.PlayerInfo{ID: p.id, Name: p.name, Driver: "browser", Model: "HTML5 audio"}
}

func (p *Player) Capabilities() playback.Capabilities {
	return playback.Capabilities{Gapless: false, Volume: true, Seek: true, StartAt: true}
}

func (p *Player) cmd(c Command) error {
	p.mu.Lock()
	closed := p.closed
	p.mu.Unlock()
	if closed {
		return ErrDisconnected
	}
	return p.send(c)
}

func (p *Player) Load(_ context.Context, item playback.StreamItem, autoplay bool) error {
	return p.cmd(Command{
		Cmd:        "load",
		URL:        item.URL,
		MIME:       item.MIME,
		Autoplay:   autoplay,
		PositionMS: item.StartAt.Milliseconds(),
		Title:      item.Meta.Title,
		Artist:     item.Meta.Artist,
		Album:      item.Meta.Album,
		ArtURL:     item.Meta.ArtURL,
		Gain:       item.Gain,
	})
}

func (p *Player) SetNext(context.Context, *playback.StreamItem) error { return nil }
func (p *Player) Play(context.Context) error                          { return p.cmd(Command{Cmd: "play"}) }

func (p *Player) Pause(context.Context) error { return p.cmd(Command{Cmd: "pause"}) }

func (p *Player) Stop(context.Context) error { return p.cmd(Command{Cmd: "stop"}) }

func (p *Player) Seek(_ context.Context, pos time.Duration) error {
	return p.cmd(Command{Cmd: "seek", PositionMS: pos.Milliseconds()})
}

func (p *Player) SetVolume(_ context.Context, pct int) error {
	return p.cmd(Command{Cmd: "volume", Volume: &pct})
}

func (p *Player) SetMute(_ context.Context, on bool) error {
	return p.cmd(Command{Cmd: "volume", Muted: &on})
}

func (p *Player) Status() <-chan playback.PlayerStatus { return p.status }

// Report queues a status message from the browser for the session, and never blocks.
func (p *Player) Report(s Status) {
	st := playback.PlayerStatus{
		State: playback.State(s.State), URI: s.URL, Position: time.Duration(s.PositionMS) * time.Millisecond,
		Duration: time.Duration(s.DurationMS) * time.Millisecond, Volume: s.Volume, Muted: s.Muted, Ended: s.Ended,
	}
	switch st.State {
	case playback.StatePlaying, playback.StatePaused, playback.StateStopped, playback.StateLoading:
	default:
		st.State = playback.StateStopped
	}
	if s.Error != "" {
		st.Err = errors.New(s.Error)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	if n := len(p.queue); n > 0 && replaces(st, p.queue[n-1]) {
		p.queue[n-1] = st
		return
	}
	p.queue = append(p.queue, st)
	if len(p.queue) > maxQueued {
		// The oldest goes when every one of them is an end or an error.
		i := max(0, slices.IndexFunc(p.queue, func(q playback.PlayerStatus) bool { return !mustKeep(q) }))
		p.queue = slices.Delete(p.queue, i, i+1)
	}
	p.wake.Signal()
}

// mustKeep reports whether the session has to see st, whatever follows it.
func mustKeep(st playback.PlayerStatus) bool { return st.Ended || st.Err != nil }

// replaces reports whether st only updates old, such as its position or volume.
func replaces(st, old playback.PlayerStatus) bool {
	return st.State == old.State && st.URI == old.URI && !mustKeep(st) && !mustKeep(old)
}

// forward passes queued statuses to the session, in order, until Close.
func (p *Player) forward() {
	defer close(p.status)
	for {
		p.mu.Lock()
		for len(p.queue) == 0 && !p.closed {
			p.wake.Wait()
		}
		if p.closed {
			p.mu.Unlock()
			return
		}
		st := p.queue[0]
		p.queue = slices.Delete(p.queue, 0, 1)
		p.mu.Unlock()
		select {
		case p.status <- st:
		case <-p.done:
			return
		}
	}
}

// Close disconnects the player and drops the statuses still queued.
func (p *Player) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.closed {
		p.closed = true
		close(p.done)
		p.wake.Signal()
	}
	return nil
}
