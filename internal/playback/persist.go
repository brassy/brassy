package playback

import (
	"time"

	"github.com/brassy/brassy/internal/events"
)

func (s *Session) publish() {
	s.publishSnapshot()
	if s.svc.bus != nil {
		snap := s.Snapshot()
		s.svc.bus.Publish(
			events.Event{Type: events.PlayerState, Key: events.PlayerState + ":" + s.id, Device: s.id, Data: snap},
		)
	}
}

// entryDuration returns the scanned duration of queue entry i, or 0 if unknown.
func (s *Session) entryDuration(i int) time.Duration {
	id := s.queue[i].TrackID
	if s.curTrack != nil && s.curTrack.ID == id {
		return time.Duration(s.curTrack.DurationMS) * time.Millisecond
	}
	if t, err := s.svc.lib.Track(s.svc.ctx, id); err == nil {
		return time.Duration(t.DurationMS) * time.Millisecond
	}
	return 0
}

func (s *Session) publishSnapshot() {
	var trackID int64
	if s.cur >= 0 && s.cur < len(s.queue) {
		trackID = s.queue[s.cur].TrackID
	}
	if trackID == 0 {
		s.curTrack = nil
	} else if s.curTrack == nil || s.curTrack.ID != trackID {
		if t, err := s.svc.lib.Track(s.svc.ctx, trackID); err == nil {
			s.curTrack = t
		} else {
			s.curTrack = nil
		}
	}
	state := s.state
	if state == StatePlaying && s.posAt.IsZero() && s.starting {
		state = StateLoading // started, but not yet confirmed at the right position
	}
	snap := &Snapshot{
		DeviceID: s.id, State: state, Index: s.cur, PositionMS: s.pos.Milliseconds(),
		Volume: s.volume, Muted: s.muted, Shuffle: s.shuffle, Repeat: s.repeat, Track: s.curTrack,
		QueueLength: len(s.queue), QueueVersion: s.version, Online: s.player != nil, Detached: s.detached,
		External: s.external(), Error: s.lastErr,
	}
	s.rev++
	snap.Rev = s.rev
	if s.player != nil {
		snap.Gapless = s.player.Capabilities().Gapless
	}
	if !s.posAt.IsZero() {
		snap.PositionAt = s.posAt.UnixMilli()
	}
	if s.dur > 0 {
		snap.DurationMS = s.dur.Milliseconds()
	} else if s.curTrack != nil {
		snap.DurationMS = s.curTrack.DurationMS
	}
	// A playing session without a sample time is held at its position until
	// the player confirms it (see holdPos); clients must not advance it.
	s.snap.Store(snap)
}

// persist writes dirty state to the database: the queue on every change, the
// position at most every 10 seconds (or immediately when force is set).
func (s *Session) persist(force bool) {
	// Starting or stopping playback is saved at once, so a restart after a pause
	// does not start the player again.
	playing := s.state == StatePlaying || (s.player == nil && s.playingWhenGone)
	if playing != s.savedPlaying {
		s.dirtyState = true
	}
	if !s.dirtyQueue && !s.dirtyState && !force && s.state != StatePlaying {
		return
	}
	if !force && !s.dirtyQueue && !s.dirtyState && time.Since(s.lastPersist) < 10*time.Second {
		return
	}
	if !force && !s.dirtyQueue && time.Since(s.lastPersist) < 2*time.Second {
		return
	}
	var queue []QueueItem
	if s.dirtyQueue || force {
		queue = append([]QueueItem{}, s.queue...)
	}
	st := persistedState{
		cur: s.cur, pos: s.position(), shuffle: s.shuffle, repeat: s.repeat, token: s.token, seq: s.seq,
		playing: playing,
	}
	if err := s.svc.saveSession(s.id, st, queue, s.dirtyQueue || force); err != nil {
		s.log.Warn().Err(err).Msg("persist session")
		return
	}
	s.dirtyQueue, s.dirtyState = false, false
	s.savedPlaying = playing
	s.lastPersist = time.Now()
}

type persistedState struct {
	cur     int
	pos     time.Duration
	shuffle bool
	repeat  string
	token   string // stream URL token, kept so the renderer's current URL is still ours
	seq     int    // last stream URL sequence number
	playing bool   // the session was playing
}

// seqSkip is how far the stream sequence jumps after a restart. Sequence numbers are
// saved lazily, so a few may have been used after the last save; skipping ahead keeps
// new URLs distinct from any the renderer still holds.
const seqSkip = 1000

// restore loads persisted state; called before the actor starts.
func (s *Session) restore(st persistedState, queue []QueueItem) {
	s.queue = queue
	s.cur = st.cur
	if s.cur >= len(queue) {
		s.cur = len(queue) - 1
	}
	s.pos = st.pos
	if st.token != "" {
		s.token = st.token
		s.seq = st.seq + seqSkip
	}
	s.shuffle = st.shuffle
	s.repeat = st.repeat
	s.savedPlaying, s.playingWhenGone = st.playing, st.playing
	if s.repeat == "" {
		s.repeat = RepeatOff
	}
	if len(queue) > 0 && s.cur >= 0 {
		s.state = StatePaused
	}
	s.publishSnapshot()
}
