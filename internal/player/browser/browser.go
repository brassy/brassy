// Package browser implements the "browser" virtual player: the web UI's own
// <audio> element, driven over the WebSocket event stream.
package browser

import (
	"context"
	"errors"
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

// Player is a browser tab acting as a player.
type Player struct {
	id   string
	name string

	mu     sync.Mutex
	send   func(Command) error
	status chan playback.PlayerStatus
	closed bool
}

// New creates a browser player. send delivers a command to the tab.
func New(clientID, name string, send func(Command) error) *Player {
	if name == "" {
		name = "Web browser"
	}
	return &Player{id: IDPrefix + clientID, name: name, send: send, status: make(chan playback.PlayerStatus, 32)}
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
	send, closed := p.send, p.closed
	p.mu.Unlock()
	if closed || send == nil {
		return ErrDisconnected
	}
	return send(c)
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

// Report forwards a status message from the browser.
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
	select {
	case p.status <- st:
	default: // the session is busy; drop rather than block the socket reader
	}
}

// Close disconnects the player.
func (p *Player) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.closed {
		p.closed = true
		close(p.status)
	}
	return nil
}
