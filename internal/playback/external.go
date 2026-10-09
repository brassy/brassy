package playback

import (
	"html"
	"net/url"
	"strings"
	"time"

	"github.com/tallica/music-server/internal/library"
)

// External is what another app plays on a detached session's player when it
// streams a track from this server, for example through the UPnP MediaServer.
type External struct {
	Track      *library.Track `json:"track"`
	State      State          `json:"state"`
	PositionMS int64          `json:"positionMs"`
	PositionAt int64          `json:"positionAt"` // unix ms at which PositionMS was sampled, 0 unless playing
	DurationMS int64          `json:"durationMs"`
}

// externalPlay is the session's record of External; it is owned by the actor.
type externalPlay struct {
	track *library.Track
	state State
	pos   time.Duration
	at    time.Time
	dur   time.Duration
}

// externalDrift is how far a reported position may stray from the running estimate
// before clients are sent an update. Clients interpolate in between, and players
// report whole seconds, so following every report would only add traffic.
const externalDrift = 2 * time.Second

// ownStream returns the track a URI streams if it is one of this server's stream
// URLs, with or without a session token, on the address this player uses for it.
func (s *Service) ownStream(info PlayerInfo, uri string) (int64, bool) {
	id, _, _, ok := ParseStreamURL(uri)
	if !ok || s.baseURL == nil {
		return 0, false
	}
	u, err := url.Parse(html.UnescapeString(strings.TrimSpace(uri)))
	if err != nil {
		return 0, false
	}
	base, err := url.Parse(s.baseURL(info))
	if err != nil || !strings.EqualFold(u.Host, base.Host) {
		return 0, false
	}
	return id, true
}

// updateExternal records what the player reports while the session is detached,
// and reports whether clients need an update.
func (s *Session) updateExternal(st PlayerStatus) bool {
	var id int64
	ok := false
	if s.player != nil && (st.State == StatePlaying || st.State == StatePaused) {
		id, ok = s.svc.ownStream(s.player.Info(), st.URI)
	}
	if !ok {
		changed := s.ext != nil
		s.ext = nil
		return changed
	}
	now := time.Now()
	e := s.ext
	if e == nil || e.track.ID != id {
		t, err := s.svc.lib.Track(s.svc.ctx, id)
		if err != nil {
			changed := s.ext != nil
			s.ext = nil
			return changed
		}
		dur := st.Duration
		if dur <= 0 {
			dur = time.Duration(t.DurationMS) * time.Millisecond
		}
		s.ext = &externalPlay{track: t, state: st.State, pos: st.Position, at: now, dur: dur}
		return true
	}
	est := e.pos
	if e.state == StatePlaying {
		est += now.Sub(e.at)
	}
	if e.state == st.State && absDur(st.Position-est) <= externalDrift {
		return false
	}
	e.state, e.pos, e.at = st.State, st.Position, now
	if st.Duration > 0 {
		e.dur = st.Duration
	}
	return true
}

// external returns what clients see of externalPlay.
func (s *Session) external() *External {
	if !s.detached || s.ext == nil {
		return nil
	}
	e := s.ext
	x := &External{Track: e.track, State: e.state, PositionMS: e.pos.Milliseconds(), DurationMS: e.dur.Milliseconds()}
	if e.state == StatePlaying {
		x.PositionAt = e.at.UnixMilli()
	}
	return x
}
