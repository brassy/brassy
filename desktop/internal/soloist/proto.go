// Package soloist talks to Spotify Soloist, Spotify's headless Spotify Connect receiver, over its
// local WebSocket API.
//
// The frames follow Spotify's published reference
// (https://developer.spotify.com/documentation/soloist/reference/websocket-api) and are not yet
// checked against a real binary, so decoding is tolerant: numbers decode as float64, missing
// fields leave the snapshot as it was, and frames of an unknown type are ignored. The exceptions
// are full snapshots: a playback_state without an item means nothing is loaded, and a
// queue_changed without upcoming entries means nothing is queued.
package soloist

import (
	"encoding/json"
	"errors"
	"math"
	"slices"
	"time"
)

// Command names, from Soloist's WebSocket reference.
const (
	CmdGetAuthState     = "get_auth_state"
	CmdGetState         = "get_state"
	CmdGetQueue         = "get_queue"
	CmdPlay             = "play"
	CmdPause            = "pause"
	CmdSkipNext         = "skip_next"
	CmdSkipPrev         = "skip_prev"
	CmdSeek             = "seek"
	CmdSetVolume        = "set_volume"
	CmdSetShuffle       = "set_shuffle"
	CmdSetRepeatContext = "set_repeat_context"
	CmdSetRepeatTrack   = "set_repeat_track"
	CmdAddToQueue       = "add_to_queue"
	CmdActivate         = "activate"
	CmdDeactivate       = "deactivate"
)

// Event types, from Soloist's WebSocket reference.
const (
	EvAuthState       = "auth_state"
	EvPlaybackState   = "playback_state"
	EvTrackChanged    = "track_changed"
	EvPlaybackChanged = "playback_changed"
	EvVolumeChanged   = "volume_changed"
	EvDeviceChanged   = "device_changed"
	EvContextChanged  = "context_changed"
	EvOptionsChanged  = "options_changed"
	EvPositionSync    = "position_sync"
	EvQueueChanged    = "queue_changed"
	EvCommandResult   = "command_result"
	EvError           = "error"
)

// Command is one command frame. Only the fields the named command takes are set; nil pointers
// are left out of the frame.
type Command struct {
	Name       string
	URI        string
	PositionMS *int64
	Volume     *int
	Enabled    *bool
	// Limit caps the entries a get_queue answers with; 0 asks for all of them.
	Limit *int
}

// errNoCommand is returned for a Command without a name.
var errNoCommand = errors.New("soloist: command has no name")

// MarshalJSON encodes the command in Soloist's envelope, {"type":"command","command":…}.
func (c Command) MarshalJSON() ([]byte, error) {
	if c.Name == "" {
		return nil, errNoCommand
	}
	return json.Marshal(struct {
		Type       string `json:"type"`
		Command    string `json:"command"`
		URI        string `json:"uri,omitempty"`
		PositionMS *int64 `json:"position_ms,omitempty"`
		Volume     *int   `json:"volume,omitempty"`
		Enabled    *bool  `json:"enabled,omitempty"`
		Limit      *int   `json:"limit,omitempty"`
	}{"command", c.Name, c.URI, c.PositionMS, c.Volume, c.Enabled, c.Limit})
}

// Event is one frame from Soloist. Which fields are set depends on Type; Raw keeps the whole
// frame for what the structs don't decode.
type Event struct {
	Type       string  `json:"type"`
	LoggedIn   *bool   `json:"logged_in"`
	IsActive   *bool   `json:"is_active"`
	DeviceName *string `json:"device_name"`
	Status     string  `json:"status"`
	Item       *Entity `json:"item"`
	// Context is what the playback plays from, in a context_changed and a playback_state.
	Context  *Entity   `json:"context"`
	Position *Position `json:"position"`
	Volume   *float64  `json:"volume"`
	Options  *Options  `json:"options"`
	// Previous and Upcoming are a queue_changed's entries: the most recently played first, and
	// the next to play first.
	Previous []QueueEntry `json:"previous"`
	Upcoming []QueueEntry `json:"upcoming"`
	// Command is the accepted command in a command_result.
	Command string `json:"command"`
	// Message says what went wrong in an error.
	Message string          `json:"message"`
	Raw     json.RawMessage `json:"-"`
}

// QueueEntry is one entry of the queue; Source is context, queue or autoplay.
type QueueEntry struct {
	UID    string  `json:"uid"`
	Source string  `json:"source"`
	Item   *Entity `json:"item"`
}

// Entity is Soloist's envelope for tracks, episodes, albums, artists and contexts.
type Entity struct {
	URI         string      `json:"uri"`
	EntityType  string      `json:"entity_type"`
	Decorations Decorations `json:"decorations"`
}

// Decorations is an entity's metadata.
type Decorations struct {
	Identity struct {
		Name string `json:"name"`
	} `json:"identity"`
	VisualIdentity struct {
		Cover []Image `json:"cover"`
	} `json:"visual_identity"`
	Parent *struct {
		Entity *Entity `json:"entity"`
	} `json:"parent"`
	Creators []struct {
		Entity *Entity `json:"entity"`
	} `json:"creators"`
	Playback Playback `json:"playback"`
}

// Playback is an entity's playback metadata.
type Playback struct {
	DurationMS float64 `json:"duration_ms"`
}

// Image is one cover image; Size is small, default, large or xlarge.
type Image struct {
	URL  string `json:"url"`
	Size string `json:"size"`
}

// Position is a position anchor: PositionMS at TimestampMS (Unix ms on Soloist's clock),
// advancing at Speed (0 while paused).
type Position struct {
	PositionMS  float64 `json:"position_ms"`
	TimestampMS float64 `json:"timestamp_ms"`
	Speed       float64 `json:"speed"`
}

// Options are the playback options; Repeat is off, context or track.
type Options struct {
	Shuffle bool   `json:"shuffle"`
	Repeat  string `json:"repeat"`
}

// decodeEvent decodes one frame. A frame without a type is an error.
func decodeEvent(data []byte) (Event, error) {
	var e Event
	if err := json.Unmarshal(data, &e); err != nil {
		return Event{}, err
	}
	if e.Type == "" {
		return Event{}, errors.New("soloist: frame has no type")
	}
	e.Raw = append(json.RawMessage(nil), data...)
	return e, nil
}

// Track is the item playing.
type Track struct {
	URI        string   `json:"uri"`
	Name       string   `json:"name"`
	Artists    []string `json:"artists"`
	Album      string   `json:"album"`
	CoverURL   string   `json:"coverUrl"`
	DurationMS int64    `json:"durationMs"`
	// Source is where a queued track comes from: context, queue or autoplay. Empty on the track
	// that plays.
	Source string `json:"source,omitempty"`
}

// Context is what the playback plays from. Name and CoverURL are empty when Soloist's frame has
// no decorations.
type Context struct {
	URI      string `json:"uri"`
	Name     string `json:"name"`
	CoverURL string `json:"coverUrl"`
}

// Snapshot is what Soloist last reported.
type Snapshot struct {
	LoggedIn   bool   `json:"loggedIn"`
	Active     bool   `json:"active"`
	DeviceName string `json:"deviceName"`
	// Playing is true while playing or buffering, so a loading track doesn't read as stopped.
	Playing bool   `json:"playing"`
	Track   *Track `json:"track"`
	// Context is the album, playlist or other source of the playback; nil when none is known.
	Context       *Context `json:"context"`
	PositionMS    int64    `json:"positionMs"`
	Volume        int      `json:"volume"`
	Shuffle       bool     `json:"shuffle"`
	RepeatContext bool     `json:"repeatContext"`
	RepeatTrack   bool     `json:"repeatTrack"`
	// Upcoming is the queue after the track, the next first, as far as Soloist reported it.
	Upcoming []Track `json:"upcoming"`
	// Previous is the queue before the track, the most recently played first, as far as Soloist
	// reported it.
	Previous []Track `json:"previous"`
	// Format is the stream Soloist last opened, from its log; nil when unknown.
	Format *Format `json:"format"`
}

// state is the snapshot plus the position anchor it is extrapolated from.
type state struct {
	snap Snapshot
	// posAt is when snap.PositionMS was measured; speed is how fast it advances from there.
	posAt time.Time
	speed float64
	// formatAt is when snap.Format was set.
	formatAt time.Time
	// next is a stream opened for a track that isn't playing yet, shown once that track starts.
	next *Format
}

// apply updates the state from one event; now stands in for a missing anchor timestamp.
//
//nolint:gocognit // a dispatch with one branch per command or object kind; split up it reads worse
func (s *state) apply(e Event, now time.Time) {
	switch e.Type {
	case EvAuthState, EvDeviceChanged:
		if e.LoggedIn != nil {
			s.snap.LoggedIn = *e.LoggedIn
			if !s.snap.LoggedIn {
				*s = state{snap: Snapshot{DeviceName: s.snap.DeviceName}}
			}
		}
		if e.IsActive != nil {
			s.snap.Active = *e.IsActive
		}
		if e.DeviceName != nil {
			s.snap.DeviceName = *e.DeviceName
		}
	case EvPlaybackState:
		s.setTrack(trackOf(e.Item), now)
		if c := contextOf(e.Context); c != nil || s.snap.Track == nil {
			s.setContext(c)
		}
		s.setStatus(e.Status, now)
		if e.Position != nil {
			s.setPosition(*e.Position, now)
		}
		if e.Volume != nil {
			s.snap.Volume = volume(*e.Volume)
		}
		if e.IsActive != nil {
			s.snap.Active = *e.IsActive
		}
		if e.Options != nil {
			s.setOptions(*e.Options)
		}
	case EvTrackChanged:
		if t := trackOf(e.Item); t != nil {
			s.setTrack(t, now)
		}
	case EvContextChanged:
		s.setContext(contextOf(e.Context))
	case EvPlaybackChanged:
		s.setStatus(e.Status, now)
	case EvVolumeChanged:
		if e.Volume != nil {
			s.snap.Volume = volume(*e.Volume)
		}
	case EvOptionsChanged:
		if e.Options != nil {
			s.setOptions(*e.Options)
		}
	case EvPositionSync:
		if e.Position != nil {
			s.setPosition(*e.Position, now)
		}
	case EvQueueChanged:
		s.snap.Previous = nil
		for _, q := range e.Previous {
			if t := trackOf(q.Item); t != nil {
				t.Source = q.Source
				s.snap.Previous = append(s.snap.Previous, *t)
			}
		}
		s.snap.Upcoming = nil
		for _, q := range e.Upcoming {
			if t := trackOf(q.Item); t != nil {
				t.Source = q.Source
				s.snap.Upcoming = append(s.snap.Upcoming, *t)
			}
		}
	}
}

// setContext sets the context. The queue of another context isn't this one's: it is dropped until
// Soloist reports the new queue.
func (s *state) setContext(c *Context) {
	if prev := s.snap.Context; prev != nil && (c == nil || c.URI != prev.URI) {
		s.snap.Upcoming, s.snap.Previous = nil, nil
	}
	s.snap.Context = c
}

// setTrack sets the track; nil means nothing is loaded. A new track takes the stream opened for
// it ahead of time. Otherwise it keeps the format only when that names it, or, naming no track,
// came within formatGrace, as the new track's stream may be logged first.
func (s *state) setTrack(t *Track, now time.Time) {
	switch prev := s.snap.Track; {
	case t == nil:
		s.snap.Format, s.next = nil, nil
	case prev == nil || prev.URI == t.URI:
		// The first track keeps a stream logged before it; next is only set while a track plays.
	case s.next != nil && s.next.uri == t.URI:
		s.snap.Format, s.formatAt, s.next = s.next, now, nil
	default:
		s.next = nil
		if f := s.snap.Format; f != nil &&
			(f.uri != "" && f.uri != t.URI || f.uri == "" && now.Sub(s.formatAt) > formatGrace) {
			s.snap.Format = nil
		}
	}
	if t != nil && (s.snap.Track == nil || s.snap.Track.URI != t.URI) {
		// The new track starts from 0 at the old speed until a position_sync says otherwise.
		s.snap.PositionMS = 0
		s.posAt = now
	}
	s.snap.Track = t
}

func (s *state) setStatus(status string, now time.Time) {
	if status == "" {
		return
	}
	s.snap.Playing = status == "playing" || status == "buffering"
	if status != "playing" {
		// Stop the position where it is, in case no position_sync with speed 0 follows.
		s.snap.PositionMS = s.position(now)
		s.posAt = now
		s.speed = 0
	}
}

func (s *state) setPosition(p Position, now time.Time) {
	s.snap.PositionMS = int64(math.Max(p.PositionMS, 0))
	s.speed = p.Speed
	s.posAt = now
	if p.TimestampMS > 0 {
		s.posAt = time.UnixMilli(int64(p.TimestampMS))
	}
}

// setFormat records a stream's format. One for a track other than the playing one waits in next.
func (s *state) setFormat(f Format, now time.Time) {
	if t := s.snap.Track; t != nil && f.uri != "" && f.uri != t.URI {
		s.next = &f
		return
	}
	s.snap.Format = &f
	s.formatAt = now
}

func (s *state) setOptions(o Options) {
	s.snap.Shuffle = o.Shuffle
	s.snap.RepeatContext = o.Repeat == "context"
	s.snap.RepeatTrack = o.Repeat == "track"
}

// snapshot is the snapshot with the position advanced to now, kept within the track.
func (s *state) snapshot(now time.Time) Snapshot {
	snap := s.snap
	snap.PositionMS = s.position(now)
	if snap.Track != nil {
		t := *snap.Track
		t.Artists = append([]string(nil), t.Artists...)
		snap.Track = &t
	}
	if snap.Context != nil {
		c := *snap.Context
		snap.Context = &c
	}
	snap.Upcoming = slices.Clone(snap.Upcoming)
	if snap.Format != nil {
		f := *snap.Format
		snap.Format = &f
	}
	return snap
}

// position is the position at now, advanced from the anchor and kept within the track.
func (s *state) position(now time.Time) int64 {
	pos := s.snap.PositionMS
	if s.speed <= 0 || s.posAt.IsZero() {
		return pos
	}
	if d := now.Sub(s.posAt); d > 0 {
		pos += int64(float64(d.Milliseconds()) * s.speed)
	}
	if t := s.snap.Track; t != nil && t.DurationMS > 0 && pos > t.DurationMS {
		pos = t.DurationMS
	}
	return pos
}

func volume(v float64) int {
	return int(math.Round(math.Min(math.Max(v, 0), 100)))
}

// trackOf turns an item into a Track; nil when there is no item.
func trackOf(e *Entity) *Track {
	if e == nil || (e.URI == "" && e.Decorations.Identity.Name == "") {
		return nil
	}
	d := e.Decorations
	t := &Track{
		URI:        e.URI,
		Name:       d.Identity.Name,
		CoverURL:   coverURL(d.VisualIdentity.Cover),
		DurationMS: int64(d.Playback.DurationMS),
	}
	if d.Parent != nil && d.Parent.Entity != nil {
		t.Album = d.Parent.Entity.Decorations.Identity.Name
	}
	for _, c := range d.Creators {
		if c.Entity != nil && c.Entity.Decorations.Identity.Name != "" {
			t.Artists = append(t.Artists, c.Entity.Decorations.Identity.Name)
		}
	}
	return t
}

// contextOf turns a context entity into a Context; nil when there is none.
func contextOf(e *Entity) *Context {
	if e == nil || e.URI == "" {
		return nil
	}
	return &Context{
		URI:      e.URI,
		Name:     e.Decorations.Identity.Name,
		CoverURL: coverURL(e.Decorations.VisualIdentity.Cover),
	}
}

// coverURL picks the cover to show: large first, then the next size that exists.
func coverURL(covers []Image) string {
	for _, size := range []string{"large", "xlarge", "default", "small"} {
		for _, c := range covers {
			if c.Size == size && c.URL != "" {
				return c.URL
			}
		}
	}
	for _, c := range covers {
		if c.URL != "" {
			return c.URL
		}
	}
	return ""
}
