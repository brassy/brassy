// Package playback owns playback state: one session (queue, position, modes)
// per player, driven by an actor goroutine, plus the registry of players
// discovered by the drivers. It knows nothing about the protocols the drivers
// speak.
package playback

import (
	"context"
	"errors"
	"time"
)

// State is a transport state.
type State string

// Transport states.
const (
	StateStopped State = "stopped"
	StatePlaying State = "playing"
	StatePaused  State = "paused"
	StateLoading State = "loading"
)

// Capabilities describe what a player can do.
type Capabilities struct {
	// MIME types the player accepts (empty means unknown: try anything).
	Formats       []string `json:"formats,omitempty"`
	MaxSampleRate int      `json:"maxSampleRate,omitempty"`
	MaxBitDepth   int      `json:"maxBitDepth,omitempty"`
	Gapless       bool     `json:"gapless"`
	Volume        bool     `json:"volume"`
	Seek          bool     `json:"seek"`
	// StartAt means Load reliably honours StreamItem.StartAt, so the session
	// never needs to seek (or mute) after starting.
	StartAt bool `json:"startAt"`
}

// PlayerInfo identifies a player.
type PlayerInfo struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Driver       string `json:"driver"` // upnp | slimproto | browser
	Model        string `json:"model,omitempty"`
	Manufacturer string `json:"manufacturer,omitempty"`
	// Address is the player's IP address, used to pick a reachable stream URL.
	Address string `json:"address,omitempty"`
}

// TrackMeta is the metadata sent to a player with each stream.
type TrackMeta struct {
	Title       string
	Artist      string
	Album       string
	AlbumArtist string
	TrackNo     int
	DiscNo      int
	Year        int
	Genre       string
	ArtURL      string
	ArtworkID   int64 // 0 without artwork
	ArtworkVer  string
	AlbumID     int64
	SampleRate  int
	BitDepth    int
	Channels    int
	Bitrate     int
	Size        int64
}

// StreamItem is one track handed to a player.
type StreamItem struct {
	TrackID  int64
	URL      string
	MIME     string
	Codec    string // as the scanner names it: "aac" or "alac" tell M4A files apart
	Meta     TrackMeta
	Duration time.Duration
	// StartAt asks the player to begin at this position. Players that cannot are
	// sought by the session once they report that playback has started.
	StartAt time.Duration
	// Gain is the ReplayGain factor to play the track at (linear, 1 is unity), or
	// 0 for none. Players that cannot apply it at the start of the track ignore it.
	Gain float64
}

// PlayerStatus is pushed by drivers whenever something changes.
type PlayerStatus struct {
	State    State
	URI      string // URI currently loaded on the player
	Position time.Duration
	Duration time.Duration
	Volume   int // 0-100, or -1 if unknown
	Muted    bool
	// Ended is set by drivers that can tell a track finished naturally.
	Ended bool
	// Detached means the player switched to another source (Spotify, line-in, ...)
	// or another controller loaded something else.
	Detached bool
	Err      error
}

// Player is implemented by every output driver (UPnP, Slimproto, browser, ...).
type Player interface {
	ID() string
	Info() PlayerInfo
	Capabilities() Capabilities
	Load(ctx context.Context, item StreamItem, autoplay bool) error
	// SetNext preloads the next item for gapless playback; nil clears it.
	// It is a no-op if !Capabilities().Gapless.
	SetNext(ctx context.Context, item *StreamItem) error
	Play(ctx context.Context) error
	Pause(ctx context.Context) error
	Stop(ctx context.Context) error
	Seek(ctx context.Context, pos time.Duration) error
	SetVolume(ctx context.Context, pct int) error
	SetMute(ctx context.Context, on bool) error
	// Status delivers status updates. The channel is closed when the player goes away.
	Status() <-chan PlayerStatus
	Close() error
}

// Errors returned by sessions.
var (
	ErrNoDevice     = errors.New("unknown device")
	ErrOffline      = errors.New("player is offline")
	ErrEmptyQueue   = errors.New("the queue is empty")
	ErrBadIndex     = errors.New("queue index out of range")
	ErrUnsupported  = errors.New("not supported by this player")
	ErrSessionStale = errors.New("session closed")
)

// PlayerError wraps an error returned by a driver.
type PlayerError struct{ Err error }

func (e *PlayerError) Error() string { return "player: " + e.Err.Error() }
func (e *PlayerError) Unwrap() error { return e.Err }
