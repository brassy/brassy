package playback

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"sort"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"

	"github.com/brassy/brassy/internal/events"
	"github.com/brassy/brassy/internal/library"
)

// Repeat modes.
const (
	RepeatOff = "off"
	RepeatOne = "one"
	RepeatAll = "all"
)

// Queue insertion modes.
const (
	ModeReplace = "replace"
	ModeAppend  = "append"
	ModeNext    = "next"
)

const (
	playerTimeout = 8 * time.Second
	loadGrace     = 15 * time.Second
	// endSlack is how close to the end a STOPPED must arrive to count as the track ending.
	endSlack = 3 * time.Second
	// commandGrace is how long reports that contradict a command just sent are
	// treated as stale. Renderers often answer a poll or send an event with the
	// old state right after a command, which would make the UI flip back and forth.
	commandGrace = 4 * time.Second
	// seekTolerance is how far a reported position may differ from a seek target
	// and still count as confirming it. A WiiM Pro Plus seeks by byte offset and
	// lands up to about 2.5 s from the target.
	seekTolerance = 3 * time.Second
	// positionJitter is how far behind our estimate a reported position may be
	// without resyncing: UPnP renderers report whole seconds.
	positionJitter = 1500 * time.Millisecond
	// pausedJitter is how far off a position reported while paused may be without
	// moving the bar: a WiiM's first PAUSED report can carry a position from up
	// to two seconds earlier, and the accurate one follows a moment later.
	pausedJitter = 2500 * time.Millisecond
	// settleGrace is how long an expectation stays in force after the player
	// confirmed it: a poll that started before the change can still answer with
	// the old state or position afterwards.
	settleGrace = time.Second
	// holdGrace is how long a held position waits for the player to confirm or
	// catch up with it once playing.
	holdGrace = commandGrace + seekTolerance
	// previousRestarts is how far into a track Previous restarts it instead of
	// going back; previousAgain is how soon after such a restart another Previous
	// goes back anyway, as pressing twice means to.
	previousRestarts = 3 * time.Second
	previousAgain    = 5 * time.Second
)

// QueueItem is one queue entry. Orig is its position in unshuffled order.
type QueueItem struct {
	TrackID int64
	Orig    int
}

// Snapshot is a session's state as seen by clients.
type Snapshot struct {
	DeviceID     string         `json:"deviceId"`
	State        State          `json:"state"`
	Index        int            `json:"index"`
	PositionMS   int64          `json:"positionMs"`
	PositionAt   int64          `json:"positionAt"` // unix ms at which PositionMS was sampled
	DurationMS   int64          `json:"durationMs"`
	Volume       int            `json:"volume"`
	Muted        bool           `json:"muted"`
	Shuffle      bool           `json:"shuffle"`
	Repeat       string         `json:"repeat"`
	Track        *library.Track `json:"track"`
	QueueLength  int            `json:"queueLength"`
	QueueVersion int64          `json:"queueVersion"`
	Online       bool           `json:"online"`
	Detached     bool           `json:"detached"`
	// External is what another app plays on the player while the session is detached,
	// when that is a track from this server.
	External *External `json:"external"`
	Gapless  bool      `json:"gapless"`
	Error    string    `json:"error,omitempty"`
	// Rev increases with every published state, so clients can drop updates that arrive out of order.
	Rev int64 `json:"rev"`
}

// Session is the playback state of one player, owned by an actor goroutine.
// All state below the marker is only touched from that goroutine.
type Session struct {
	id   string
	svc  *Service
	log  zerolog.Logger
	cmds chan func()
	done chan struct{}
	snap atomic.Pointer[Snapshot]

	// actor-owned
	player   Player
	statusCh <-chan PlayerStatus
	queue    []QueueItem
	cur      int
	state    State
	pos      time.Duration
	posAt    time.Time
	dur      time.Duration
	volume   int
	muted    bool
	shuffle  bool
	repeat   string
	detached bool
	ext      *externalPlay // what another app plays while detached
	lastErr  string

	token       string
	seq         int
	curURL      string
	nextURL     string
	nextPos     int
	nextTrack   int64
	nextDur     time.Duration
	expectStop  bool
	loadStarted time.Time

	version  int64
	rev      int64
	curTrack *library.Track

	// Expected results of recent commands; contradicting reports are ignored until they expire.
	expState      State
	expStateUntil time.Time
	expPosUntil   time.Time
	expVol        int
	expVolUntil   time.Time
	expMute       bool
	expMuteUntil  time.Time
	// startAt is a position to seek to once the player reports that the loaded
	// track is playing. Renderers reject or ignore Seek while still buffering.
	startAt time.Duration
	// startMuted is set while the player is muted to hide the start of a track
	// that is about to be sought to startAt.
	startMuted bool
	// seekLimit bounds all attempts of the deferred seek to startAt together,
	// since they block the actor.
	seekLimit time.Duration
	// starting is set from a load until the player confirms the start position;
	// meanwhile the session is shown as loading.
	starting bool
	// pendingSeek is set when a seek while paused is kept until Play: some
	// renderers (a WiiM Pro Plus) start playing when they seek, so the seek is
	// sent together with Play instead.
	pendingSeek bool
	// holdUntil bounds how long a held position (see holdPos) waits for the
	// player to confirm it before the estimate runs anyway.
	holdUntil time.Time
	// holdRef is the last position reported while held (if holdSeen), to tell
	// when playback actually moves.
	holdRef  time.Duration
	holdSeen bool
	// restartedAt is when Previous last restarted the track (see previousAgain).
	restartedAt time.Time
	// staleOrphan is set once a report of playing past the end of the current
	// entry, after a restart, has been logged.
	staleOrphan bool
	scrobbled   bool
	lastPersist time.Time
	// savedPlaying is whether the last saved state was playing. playingWhenGone is
	// whether it was playing when its player went away (offline, or not yet back
	// after a restart): that is saved as playing, since the user did not pause it.
	// resumeOnReturn is playingWhenGone as it was when the player came back: whether
	// playback the player reports then, left over from before, is continued. It
	// holds for that return only.
	savedPlaying, playingWhenGone, resumeOnReturn bool
	dirtyQueue                                    bool
	dirtyState                                    bool
}

func newSession(svc *Service, id string) *Session {
	s := &Session{
		id: id, svc: svc, log: svc.log.With().Str("session", id).Logger(),
		cmds: make(chan func(), 16), done: make(chan struct{}),
		cur: -1, state: StateStopped, volume: -1, repeat: RepeatOff, token: newToken(), nextPos: -1,
		seekLimit: playerTimeout,
	}
	s.publishSnapshot()
	return s
}

func (s *Session) run(ctx context.Context) {
	defer close(s.done)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			s.persist(true)
			return
		case fn := <-s.cmds:
			fn()
		case st, ok := <-s.statusCh:
			if !ok {
				s.statusCh = nil
				continue
			}
			s.handleStatus(st)
		case <-ticker.C:
			s.tick()
		}
	}
}

// do runs fn on the actor goroutine and waits for its result.
func (s *Session) do(ctx context.Context, fn func() error) error {
	errc := make(chan error, 1)
	select {
	case s.cmds <- func() { errc <- fn() }:
	case <-ctx.Done():
		return ctx.Err()
	case <-s.done:
		return ErrSessionStale
	}
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-s.done:
		return ErrSessionStale
	}
}

// ID returns the device id.
func (s *Session) ID() string { return s.id }

// Snapshot returns the latest published state without blocking.
func (s *Session) Snapshot() Snapshot {
	snap := *s.snap.Load()
	if snap.State == StatePlaying && snap.PositionAt > 0 {
		elapsed := time.Now().UnixMilli() - snap.PositionAt
		snap.PositionMS += elapsed
		snap.PositionAt += elapsed
		if snap.DurationMS > 0 {
			snap.PositionMS = min(snap.PositionMS, snap.DurationMS)
		}
	}
	return snap
}

func (s *Session) playerCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(s.svc.ctx, playerTimeout)
}

// position estimates the current playback position.
func (s *Session) position() time.Duration {
	if s.state == StatePlaying && !s.posAt.IsZero() {
		p := s.pos + time.Since(s.posAt)
		if s.dur > 0 && p > s.dur {
			p = s.dur
		}
		return p
	}
	return s.pos
}

func (s *Session) setPos(p time.Duration) {
	s.pos = p
	s.posAt = time.Now()
	s.starting = false
}

// holdPos shows p without advancing it until the player confirms it is playing
// there (see syncPos).
func (s *Session) holdPos(p time.Duration) {
	s.pos, s.posAt = p, time.Time{}
	s.holdUntil = time.Now().Add(holdGrace)
	s.holdSeen = false
}

// --- player attachment -----------------------------------------------------

func (s *Session) attach(p Player) {
	if s.player == p {
		return
	}
	if s.player != nil {
		s.playerGone()
	}
	s.player = p
	s.statusCh = nil
	if p != nil {
		s.resumeOnReturn, s.playingWhenGone = s.playingWhenGone, false
		s.staleOrphan = false
		s.statusCh = p.Status()
		s.detached, s.ext = false, nil
		s.lastErr = ""
	}
	s.publish()
}

// playerGone pauses the session where its player left off, also when another
// player takes that one's place at once.
func (s *Session) playerGone() {
	s.playingWhenGone = s.state == StatePlaying || s.state == StateLoading
	if s.playingWhenGone {
		s.pos = s.position()
	}
	s.state = StatePaused
	if s.cur < 0 || len(s.queue) == 0 {
		s.state = StateStopped
	}
	s.curURL, s.nextURL, s.nextPos = "", "", -1
}

// --- status handling --------------------------------------------------------

func (s *Session) ourURL(uri string) bool {
	_, token, _, ok := ParseStreamURL(uri)
	return ok && token == s.token
}

// resumeSlack is how far a player's elapsed time may lag the persisted position
// before the persisted one is trusted instead (see handleStatus).
const resumeSlack = 5 * time.Second

func (s *Session) handleStatus(st PlayerStatus) {
	s.log.Trace().Str("state", string(st.State)).Str("uri", st.URI).Dur("pos", st.Position).
		Dur("dur", st.Duration).Int("vol", st.Volume).Bool("muted", st.Muted).Str("ours", string(s.state)).
		Int("index", s.cur).Msg("player status")
	now := time.Now()
	changed := s.followVolume(st, now)
	if s.detached {
		if s.updateExternal(st) || changed {
			s.publish()
		}
		return
	}
	if st.Err != nil {
		s.lastErr = st.Err.Error()
	}
	loading := s.state == StateLoading && time.Since(s.loadStarted) < loadGrace
	if s.takenOver(st, loading) || s.continueOrphan(st, loading) || s.gaplessAdvance(st) {
		return
	}
	// While loading, reports about any other URI are stale: the renderer has
	// not switched yet. That includes a stream from before a restart or a queue
	// replacement, whose token is no longer ours.
	if loading && hasScheme(st.URI) && s.curURL != "" && !SameStream(st.URI, s.curURL) {
		s.log.Debug().Str("uri", st.URI).Str("expected", s.curURL).Msg("ignoring report about the previous item")
		return
	}
	// Reports about another of our own streams outside a load: the renderer
	// really plays that entry (for example after a failed load), so adopt it
	// rather than ignoring the player forever. With no stream of our own yet (after
	// a restart), a renderer playing or paused on one of our URLs is followed too:
	// it may have moved on by itself while Brassy was down.
	adopted := false
	active := st.State == StatePlaying || st.State == StatePaused
	if st.URI != "" && !SameStream(st.URI, s.curURL) && s.ourURL(st.URI) && (s.curURL != "" || active) {
		if !s.adopt(st.URI) {
			s.log.Debug().Str("uri", st.URI).Str("expected", s.curURL).Msg("ignoring report about another stream")
			return
		}
		adopted = true
	}

	// The scanned duration is authoritative; renderers can report the previous
	// item's duration for a while after switching. Use theirs only as a fallback.
	if s.dur == 0 && st.Duration > 0 && (st.URI == "" || SameStream(st.URI, s.curURL)) {
		s.dur = st.Duration
	}
	atEnd := st.State == StateStopped && s.dur > 0 && s.stopPos(st) >= s.dur-endSlack
	if now.Before(s.expStateUntil) && st.State != s.expState && !atEnd {
		// The renderer has not caught up with our last command yet.
		if changed {
			s.publish()
		}
		return
	}
	// A report confirms a command only once it is past a pending seek too: after a
	// seek, renderers can still report PLAYING at the old position, then stop for
	// a moment while they actually seek.
	if !now.Before(s.expPosUntil) || absDur(st.Position-s.position()) <= seekTolerance {
		settle(&s.expStateUntil)
	}
	stateChanged, done := s.followState(st, now, loading)
	if done {
		return
	}
	if changed || stateChanged {
		s.dirtyState = true
	}
	if adopted {
		s.preloadNext() // the renderer's own next URI, if any, is from before
	}
	s.publish()
}

// followVolume takes volume and mute from st, skipping stale reports, and reports a change.
func (s *Session) followVolume(st PlayerStatus, now time.Time) bool {
	changed := false
	if st.Volume >= 0 {
		switch {
		case now.Before(s.expVolUntil) && st.Volume != s.expVol:
			// Stale report from before our SetVolume.
		case st.Volume != s.volume:
			s.volume, changed = st.Volume, true
			fallthrough
		default:
			s.expVolUntil = time.Time{}
		}
	}
	switch {
	case s.startMuted:
		// We muted the player to hide the start of a track; that is not the
		// user's setting, so mute reports are ignored until we unmute.
	case now.Before(s.expMuteUntil) && st.Muted != s.expMute:
	case st.Muted != s.muted:
		s.muted, changed = st.Muted, true
		fallthrough
	default:
		s.expMuteUntil = time.Time{}
	}
	return changed
}

// takenOver detaches the session if another controller or input has the player, and reports it.
func (s *Session) takenOver(st PlayerStatus, loading bool) bool {
	// That includes an idle session: an app playing on the player (for example the WiiM Home app playing
	// from Brassy's own MediaServer, whose URLs carry no session token) must not
	// show up as this session playing its current entry.
	// Only real URIs count: renderers report placeholders like "THIRD-DLNA" too.
	foreign := hasScheme(st.URI) && !s.ourURL(st.URI) && (st.State == StatePlaying || st.State == StatePaused)
	// A driver's input-mode flag (LinkPlay) is read less often than the transport
	// state and lags behind: after we take the player back, it can still say
	// Spotify while our stream plays. Our own URI, or a load in progress, wins.
	otherInput := st.Detached && !loading && !s.ourURL(st.URI)
	if otherInput || (foreign && !loading) {
		s.log.Info().Str("uri", st.URI).Msg("player taken over by another source; detaching")
		s.detached = true
		s.updateExternal(st)
		if s.state == StatePlaying {
			s.pos = s.position()
		}
		s.state = StateStopped
		s.curURL, s.nextURL, s.nextPos = "", "", -1
		s.publish()
		return true
	}
	return false
}

// continueOrphan handles a player playing on from before a restart, and reports whether it did.
func (s *Session) continueOrphan(st PlayerStatus, loading bool) bool {
	// A player still playing from before Brassy restarted, which reports no URI (a
	// Slimproto player plays on from its buffer, but the stream it was fetching was
	// cut): continue the current entry there, so the rest streams from this server.
	// The persisted position is used when the player's elapsed time is far behind it,
	// as the old stream may have started part-way into the track.
	if st.URI == "" && s.curURL == "" && !loading && st.State == StatePlaying && s.cur >= 0 &&
		s.cur < len(s.queue) && s.player.Capabilities().StartAt {
		// An elapsed time past the end of the entry is not playback of it: a WiiM
		// left idle at the end of the queue can report one. The report is ignored,
		// so the session does not show it as playing either.
		if d := s.entryDuration(s.cur); d > 0 && st.Position >= d {
			if !s.staleOrphan {
				s.log.Debug().Dur("position", st.Position).Dur("duration", d).
					Msg("player reports playing past the end of the current entry; not continuing it")
				s.staleOrphan = true
			}
			return true
		}
		// A session that was not playing when its player went away (offline, or
		// Brassy stopped) is not started again: a player that went silent when its
		// stream was cut (a WiiM) still reports playing, with its elapsed time running
		// on, and so does a WiiM whose Squeezelite client reconnects while Spotify
		// plays on it, which a start of ours would take back. Play starts it from the
		// saved position.
		if !s.resumeOnReturn {
			if !s.staleOrphan {
				s.log.Debug().
					Msg("player reports playing, but the session was not playing when it went away; not continuing it")
				s.staleOrphan = true
			}
			return true
		}
		s.resumeOnReturn = false
		pos := st.Position
		if s.pos > pos+resumeSlack {
			pos = s.pos
		}
		s.log.Info().Int("index", s.cur).Dur("position", pos).
			Msg("player still plays from before the restart; continuing the current entry")
		if err := s.loadAt(s.cur, true, pos); err != nil {
			s.log.Warn().Err(err).Msg("continue playback after restart")
		}
		s.publish()
		return true
	}
	return false
}

// gaplessAdvance follows the renderer onto the preloaded URI, and reports whether it did.
func (s *Session) gaplessAdvance(st PlayerStatus) bool {
	if st.URI != "" && s.nextURL != "" && SameStream(st.URI, s.nextURL) {
		s.log.Debug().Int("from", s.cur).Int("to", s.nextPos).Msg("gapless advance")
		s.cur = s.nextPos
		s.curURL = s.nextURL
		s.nextURL, s.nextPos, s.nextTrack = "", -1, 0
		s.scrobbled = false
		s.dur = s.nextDur
		s.state = st.State
		if s.state == "" || s.state == StateStopped {
			s.state = StatePlaying
		}
		// The new track has only just started; a larger reported position is
		// left over from the previous track and would show the bar at 100 %.
		pos := st.Position
		if pos > endSlack {
			pos = 0
		}
		s.setPos(pos)
		s.expPosUntil = time.Now().Add(loadGrace)
		if s.dur == 0 {
			s.dur = st.Duration
		}
		s.dirtyState = true
		s.preloadNext()
		s.publish()
		return true
	}
	return false
}

// followState follows st's transport state; done means skip the rest, publishing included.
func (s *Session) followState(st PlayerStatus, now time.Time, loading bool) (changed, done bool) {
	switch st.State {
	case StatePlaying:
		return s.followPlaying(st, now), false
	case StatePaused:
		return s.followPaused(st), false
	case StateStopped:
		return s.followStopped(st, loading)
	case StateLoading:
		// Transitioning; keep our own state.
	default:
		if st.Position > 0 {
			s.setPos(st.Position)
		}
	}
	return false, false
}

// followPlaying follows a playing report, and reports whether the state changed.
func (s *Session) followPlaying(st PlayerStatus, now time.Time) bool {
	prev := s.state
	changed := s.state != StatePlaying
	wasLoading := s.state == StateLoading
	s.state = StatePlaying
	s.expectStop = false
	s.pendingSeek = false // resumed elsewhere (the device's own app): follow it
	// A player we did not start cannot be playing at the very end of the
	// track: a WiiM Pro Plus reports the duration as its position for a
	// moment while another app takes over.
	bogusEnd := prev == StateStopped || prev == StatePaused
	bogusEnd = bogusEnd && s.dur > 0 && st.Position >= s.dur-endSlack
	if wasLoading {
		s.holdUntil = now.Add(holdGrace)
		// Playback has started; far-off reports are only distrusted for a
		// little longer. Our estimate runs once a report confirms the start
		// position (until then the UI shows the player as loading).
		if limit := now.Add(commandGrace); s.expPosUntil.After(limit) {
			s.expPosUntil = limit
		}
	}
	if bogusEnd {
		s.holdPos(s.pos)
	} else {
		s.syncPos(st.Position, prev == StatePlaying)
	}
	if wasLoading {
		if s.startAt > 0 {
			s.seekToStart(st.Position)
		} else if s.startMuted {
			s.scheduleUnmute()
		}
		s.preloadNext()
	}
	return changed
}

// followPaused follows a paused report, and reports whether the state changed.
func (s *Session) followPaused(st PlayerStatus) bool {
	prev := s.state
	changed := s.state != StatePaused
	if s.state == StatePlaying {
		s.pos = s.position() // freeze our estimate where the player paused
	}
	s.state = StatePaused
	// After a pause the renderer reports the whole second it stopped in;
	// keep our finer estimate rather than jumping back to it.
	s.syncPos(st.Position, prev == StatePlaying || prev == StatePaused)
	return changed
}

// followStopped follows a stopped report; done means skip the rest, publishing included.
func (s *Session) followStopped(st PlayerStatus, loading bool) (changed, done bool) {
	if loading {
		return false, true
	}
	if s.expectStop {
		s.expectStop = false
		if s.state != StateStopped {
			s.state = StateStopped
			return true, false
		}
		return false, false
	}
	ended := st.Ended || (s.state == StatePlaying && s.dur > 0 && s.stopPos(st) >= s.dur-endSlack)
	if ended && s.cur >= 0 {
		s.onTrackEnd()
		return false, true
	}
	if s.state != StateStopped {
		// Stopped by another app or the device: keep where it stopped, so
		// the bar shows it and play resumes there.
		s.pos = s.position()
		s.state = StateStopped
		return true, false
	}
	return false, false
}

// stopPos is where playback stopped, for telling the end of a track from a stop.
// It is our own estimate, or the player's report when that is a little ahead of
// it. Reports further ahead are not trusted: renderers can report the previous
// item's position, and a WiiM Pro Plus reports the full track duration whenever it
// is stopped, even mid-track.
func (s *Session) stopPos(st PlayerStatus) time.Duration {
	est := s.position()
	if (st.URI == "" || SameStream(st.URI, s.curURL)) && !time.Now().Before(s.expPosUntil) &&
		st.Position > est && st.Position-est <= endSlack {
		return st.Position
	}
	return est
}

// syncPos adopts a reported position unless it is a stale report from before a
// load or seek, or only slightly off our estimate: renderers report whole
// seconds, and following each report makes progress bars stutter. While playing,
// only reports behind the estimate are smoothed; while paused, both directions,
// with a wider margin.
func (s *Session) syncPos(p time.Duration, smooth bool) {
	if s.pendingSeek {
		return // the renderer is still at the old position until Play
	}
	est := s.position()
	if time.Now().Before(s.expPosUntil) {
		if absDur(p-est) > seekTolerance {
			return
		}
		settle(&s.expPosUntil)
	}
	if s.state == StatePlaying && s.posAt.IsZero() {
		// The held position is confirmed. Players report a position before
		// playback actually moves (a WiiM keeps reporting the same second
		// while it rebuffers after a seek), and can land a little before the
		// target (it seeks by byte offset). So the bar stays held, shown as
		// playing, until the reported position advances and has caught up;
		// then it runs from whichever is further, never stepping back.
		behind := est - p
		if absDur(behind) > seekTolerance {
			s.setPos(p)
			return
		}
		moving := s.holdSeen && p > s.holdRef
		s.holdRef, s.holdSeen, s.starting = p, true, false
		if !moving || behind >= positionJitter {
			return
		}
		s.setPos(max(est, p))
		return
	}
	if smooth && (!s.posAt.IsZero() || s.state != StatePlaying) {
		diff, jitter := est-p, positionJitter
		if s.state != StatePlaying {
			diff, jitter = absDur(diff), pausedJitter
		}
		if diff >= 0 && diff < jitter {
			return
		}
	}
	s.setPos(p)
}

// settle shortens a pending expectation to settleGrace once the player has
// confirmed it.
func settle(until *time.Time) {
	if limit := time.Now().Add(settleGrace); until.After(limit) {
		*until = limit
	}
}

func absDur(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

// expect records the result of a command so contradicting reports are ignored for a while.
func (s *Session) expect(state State) {
	s.expState = state
	s.expStateUntil = time.Now().Add(commandGrace)
}

// adopt makes the queue entry the renderer reports current: the entry at the
// current position if it is the same track, otherwise the nearest queue entry
// with that track. It reports false if the track is not in the queue.
func (s *Session) adopt(uri string) bool {
	trackID, _, _, ok := ParseStreamURL(uri)
	if !ok {
		return false
	}
	best := -1
	for i, it := range s.queue {
		if it.TrackID != trackID {
			continue
		}
		if best < 0 || absInt(i-s.cur) < absInt(best-s.cur) {
			best = i
		}
	}
	if best < 0 {
		return false
	}
	s.log.Info().Str("uri", uri).Int("index", best).Msg("renderer plays another of our queue entries; following it")
	if best != s.cur {
		s.cur = best
		s.scrobbled = false
		s.dirtyState = true
	}
	// Use the scanned duration: after a gapless switch, a WiiM keeps reporting the
	// previous track's duration, which would cap the position at that length.
	s.dur = 0
	if t, err := s.svc.lib.Track(s.svc.ctx, trackID); err == nil {
		s.dur = time.Duration(t.DurationMS) * time.Millisecond
	}
	s.curURL = uri
	s.nextURL, s.nextPos, s.nextTrack = "", -1, 0
	return true
}

func absInt(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func (s *Session) onTrackEnd() {
	s.recordPlayIfDue(true)
	np := s.nextPosition(false)
	if np < 0 {
		s.stopAtEnd()
		return
	}
	if err := s.load(np, true); err != nil {
		s.log.Warn().Err(err).Msg("advance to next track")
	}
}

func (s *Session) tick() {
	if s.state == StatePlaying {
		s.recordPlayIfDue(false)
		s.publish()
	}
	if s.startMuted && time.Since(s.loadStarted) > loadGrace {
		s.unmuteAfterStart() // never leave the player muted
	}
	if s.state == StatePlaying && s.posAt.IsZero() && !time.Now().Before(s.holdUntil) {
		s.posAt, s.starting = time.Now(), false // no confirming report came; estimate from here
		s.publish()
	}
	if s.state == StateLoading && time.Since(s.loadStarted) > loadGrace {
		s.state = StateStopped
		s.lastErr = "the player did not start playback"
		s.publish()
	}
	s.persist(false)
}

// recordPlayIfDue logs a play once 50% of the track or 4 minutes have been heard.
func (s *Session) recordPlayIfDue(ending bool) {
	if s.scrobbled || s.cur < 0 || s.cur >= len(s.queue) {
		return
	}
	p := s.position()
	threshold := 4 * time.Minute
	if s.dur > 0 && s.dur/2 < threshold {
		threshold = s.dur / 2
	}
	if p >= threshold || (ending && s.dur > 0) {
		s.scrobbled = true
		s.svc.recordPlay(s.queue[s.cur].TrackID, s.id)
	}
}

// --- loading and gapless --------------------------------------------------------

// nextPosition returns the queue position after the current one, or -1.
// Automatic advances honour repeat-one; user "next" does not. Entries that
// can't be played are skipped.
func (s *Session) nextPosition(user bool) int {
	if len(s.queue) == 0 {
		return -1
	}
	step := func(p int) int { return s.after(p, user) }
	if !user && s.repeat == RepeatOne && s.cur >= 0 {
		return s.playableFrom(s.cur, step)
	}
	return s.playableFrom(step(s.cur), step)
}

// after returns the position following p, wrapping with repeat-all (and on a
// user's "next" with repeat-one), or -1 at the end of the queue.
func (s *Session) after(p int, user bool) int {
	if p+1 < len(s.queue) {
		return p + 1
	}
	if s.repeat == RepeatAll || (user && s.repeat == RepeatOne) {
		return 0
	}
	return -1
}

// before returns the position preceding p, wrapping with repeat-all, or -1.
func (s *Session) before(p int) int {
	if p-1 >= 0 {
		return p - 1
	}
	if s.repeat == RepeatAll {
		return len(s.queue) - 1
	}
	return -1
}

// playableFrom returns pos, or the first position step reaches from it whose
// track can be played, or -1 when none can. Entries of a switched-off music
// folder (or of tracks gone from the library) stay in the queue but are skipped.
func (s *Session) playableFrom(pos int, step func(int) int) int {
	for range len(s.queue) {
		if pos < 0 || pos >= len(s.queue) {
			return -1
		}
		if s.playable(pos) {
			return pos
		}
		pos = step(pos)
	}
	return -1
}

// playable reports whether the library still has the track at pos. A lookup
// that fails for another reason counts as playable, so loading it reports the error.
func (s *Session) playable(pos int) bool {
	ts, err := s.svc.lib.Tracks(s.svc.ctx, []int64{s.queue[pos].TrackID})
	return err != nil || len(ts) > 0
}

// stopAtEnd stops the session as at the end of the queue.
func (s *Session) stopAtEnd() {
	s.state = StateStopped
	s.pos = 0
	s.curURL, s.nextURL, s.nextPos = "", "", -1
	s.dirtyState = true
	s.publish()
}

func (s *Session) item(pos int) (StreamItem, error) {
	if pos < 0 || pos >= len(s.queue) {
		return StreamItem{}, ErrBadIndex
	}
	ts, err := s.svc.lib.Tracks(s.svc.ctx, []int64{s.queue[pos].TrackID})
	if err != nil {
		return StreamItem{}, err
	}
	if len(ts) == 0 {
		return StreamItem{}, fmt.Errorf("track %d: %w", s.queue[pos].TrackID, library.ErrNotFound)
	}
	s.seq++
	var info PlayerInfo
	if s.player != nil {
		info = s.player.Info()
	}
	return s.svc.streamItem(info, ts[0], s.token, s.seq, s.shuffle), nil
}

// load starts playing queue position pos.
func (s *Session) load(pos int, autoplay bool) error {
	return s.loadAt(pos, autoplay, 0)
}

// loadAt loads queue position pos, asking the player to start at startAt.
func (s *Session) loadAt(pos int, autoplay bool, startAt time.Duration) error {
	if s.player == nil {
		return ErrOffline
	}
	item, err := s.item(pos)
	if err != nil {
		return err
	}
	item.StartAt = startAt
	if startAt == 0 && s.startMuted {
		s.unmuteAfterStart() // a new track must not inherit a muted start
	}
	s.recordPlayIfDue(false)
	s.cur = pos
	s.curURL = item.URL
	s.nextURL, s.nextPos, s.nextTrack = "", -1, 0
	s.dur = item.Duration
	// Show the resume position straight away; until the player reaches it, its
	// reports (0:00, or the previous item's position) are ignored.
	s.holdPos(startAt)
	s.starting = true
	s.pendingSeek = false
	s.scrobbled = false
	s.detached, s.ext = false, nil
	s.resumeOnReturn = false
	s.lastErr = ""
	s.expectStop = false
	s.state = StateLoading
	s.loadStarted = time.Now()
	s.expStateUntil = time.Time{}
	// Until the player reports a position near startAt, its reports are about
	// what it played before (a WiiM reports the new URI with the old track's
	// position for a moment).
	s.expPosUntil = s.loadStarted.Add(loadGrace)
	s.startAt = 0
	s.dirtyState = true
	s.publish()
	ctx, cancel := s.playerCtx()
	defer cancel()
	if err := s.player.Load(ctx, item, autoplay); err != nil {
		s.state = StateStopped
		s.lastErr = err.Error()
		s.publish()
		return &PlayerError{err}
	}
	if !autoplay {
		s.state = StatePaused
		s.publish()
	}
	return nil
}

// loadFrom loads queue position pos and resumes it at startAt.
//
// Players that honour StreamItem.StartAt start there directly. Others (UPnP
// renderers, which usually reject Seek before playback) are muted, started,
// sought once they report playing, and unmuted, so the beginning of the track
// is never heard.
func (s *Session) loadFrom(pos int, startAt time.Duration) error {
	if s.player == nil {
		return ErrOffline
	}
	caps := s.player.Capabilities()
	if startAt <= time.Second || !caps.Seek {
		return s.load(pos, true)
	}
	if !caps.StartAt && caps.Volume && !s.muted {
		c, cancel := s.playerCtx()
		err := s.player.SetMute(c, true)
		cancel()
		if err == nil {
			s.startMuted = true // internal: the UI keeps showing the user's setting
		}
	}
	if err := s.loadAt(pos, true, startAt); err != nil {
		if s.startMuted {
			s.unmuteAfterStart()
		}
		return err
	}
	s.startAt = startAt
	return nil
}

// resumeAt resumes a paused player at target, after a seek made while paused.
// Seeking right before Play is unreliable (a WiiM Pro Plus starts playing on the
// seek, and the following Play can resume the old position), so this works like
// loadFrom: mute, play, seek once the player reports playing, then unmute.
func (s *Session) resumeAt(target time.Duration) error {
	s.pendingSeek = false
	if !s.player.Capabilities().StartAt && s.player.Capabilities().Volume && !s.muted {
		c, cancel := s.playerCtx()
		err := s.player.SetMute(c, true)
		cancel()
		if err == nil {
			s.startMuted = true
		}
	}
	c, cancel := s.playerCtx()
	err := s.player.Play(c)
	cancel()
	if err != nil {
		if s.startMuted {
			s.unmuteAfterStart()
		}
		return &PlayerError{err}
	}
	s.log.Debug().Dur("position", target).Msg("resuming at the position sought while paused")
	s.state = StateLoading
	s.loadStarted = time.Now()
	s.startAt = target
	s.holdPos(target)
	s.starting = true
	s.expPosUntil = s.loadStarted.Add(loadGrace)
	s.expect(StatePlaying) // the player still reports PAUSED for a moment
	s.publish()
	return nil
}

// seekToStart performs the deferred seek recorded by loadFrom, unless the player
// already started at the right position (reported is its first PLAYING position).
func (s *Session) seekToStart(reported time.Duration) {
	target := s.startAt
	s.startAt = 0
	defer s.scheduleUnmute()
	if absDur(reported-target) <= endSlack {
		s.setPos(reported)
		s.expPosUntil = time.Time{}
		return
	}
	ctx, cancel := context.WithTimeout(s.svc.ctx, s.seekLimit)
	defer cancel()
	var err error
	for try := 0; try < 5 && ctx.Err() == nil; try++ {
		if err = s.player.Seek(ctx, target); err == nil {
			s.log.Debug().Dur("position", target).Dur("reported", reported).Msg("resuming at the saved position")
			// Hold the position until the renderer reports it got there; it
			// may take a moment to rebuffer.
			s.holdPos(target)
			s.expPosUntil = time.Now().Add(commandGrace)
			s.expect(StatePlaying) // ignore STOPPED/TRANSITIONING blips while seeking
			return
		}
		select {
		case <-time.After(300 * time.Millisecond):
		case <-ctx.Done():
		}
	}
	s.log.Warn().Err(err).Dur("position", target).Msg("could not resume at the saved position")
	s.expPosUntil = time.Time{}
}

// scheduleUnmute lifts a start mute shortly after the seek, once the renderer
// has flushed the audio from the old position. A newer start keeps its own mute.
func (s *Session) scheduleUnmute() {
	if !s.startMuted {
		return
	}
	started := s.loadStarted
	go func() {
		time.Sleep(400 * time.Millisecond)
		_ = s.do(s.svc.ctx, func() error {
			if s.startMuted && s.loadStarted.Equal(started) {
				s.unmuteAfterStart()
			}
			return nil
		})
	}()
}

// unmuteAfterStart restores sound after a muted start.
func (s *Session) unmuteAfterStart() {
	s.startMuted = false
	if s.player == nil {
		return
	}
	c, cancel := s.playerCtx()
	defer cancel()
	if err := s.player.SetMute(c, false); err != nil {
		s.log.Warn().Err(err).Msg("could not unmute after resuming")
	}
	s.expMute, s.expMuteUntil = s.muted, time.Now().Add(commandGrace)
}

// preloadNext hands the following item to gapless-capable players.
func (s *Session) preloadNext() {
	if s.player == nil || !s.player.Capabilities().Gapless || s.state == StateStopped {
		return
	}
	np := s.nextPosition(false)
	if np < 0 {
		if s.nextURL != "" {
			ctx, cancel := s.playerCtx()
			defer cancel()
			_ = s.player.SetNext(ctx, nil)
			s.nextURL, s.nextPos, s.nextTrack = "", -1, 0
		}
		return
	}
	if s.nextURL != "" && s.nextPos == np && s.nextTrack == s.queue[np].TrackID {
		return
	}
	item, err := s.item(np)
	if err != nil {
		s.log.Warn().Err(err).Msg("preload next")
		return
	}
	ctx, cancel := s.playerCtx()
	defer cancel()
	if err := s.player.SetNext(ctx, &item); err != nil {
		s.log.Warn().Err(err).Msg("SetNext failed; falling back to non-gapless advance")
		s.nextURL, s.nextPos, s.nextTrack = "", -1, 0
		return
	}
	s.nextURL, s.nextPos, s.nextTrack, s.nextDur = item.URL, np, item.TrackID, item.Duration
}

// --- commands ----------------------------------------------------------------

func (s *Session) requirePlayer() error {
	if s.player == nil {
		return ErrOffline
	}
	return nil
}

// Play starts playback at index, or resumes.
func (s *Session) Play(ctx context.Context, index *int) error {
	return s.do(ctx, func() error {
		if err := s.requirePlayer(); err != nil {
			return err
		}
		if len(s.queue) == 0 {
			return ErrEmptyQueue
		}
		if index != nil {
			if *index < 0 || *index >= len(s.queue) {
				return ErrBadIndex
			}
			return s.playFrom(*index)
		}
		if s.state == StatePaused && s.curURL != "" && !s.detached && s.pendingSeek {
			return s.resumeAt(s.pos)
		}
		if s.state == StatePaused && s.curURL != "" && !s.detached {
			c, cancel := s.playerCtx()
			defer cancel()
			if err := s.player.Play(c); err != nil {
				return &PlayerError{err}
			}
			s.state = StatePlaying
			// Hold the position until the renderer reports playing near it: after
			// a seek while paused, a WiiM first reports the old position, 0:00 or
			// the track's duration.
			s.holdPos(s.pos)
			if limit := time.Now().Add(commandGrace); limit.After(s.expPosUntil) {
				s.expPosUntil = limit
			}
			s.expect(StatePlaying)
			s.publish()
			return nil
		}
		if s.state == StatePlaying || s.state == StateLoading {
			return nil
		}
		// Stopped, detached or restored after a restart: reload and resume.
		pos := max(s.cur, 0)
		if !s.playable(pos) {
			return s.playFrom(pos)
		}
		return s.loadFrom(pos, s.pos)
	})
}

// Pause pauses playback.
func (s *Session) Pause(ctx context.Context) error {
	return s.do(ctx, func() error {
		if err := s.requirePlayer(); err != nil {
			return err
		}
		if s.state != StatePlaying && s.state != StateLoading {
			return nil
		}
		// Where the user pressed pause; the renderer pauses about when the command
		// arrives, not when its answer comes back.
		pos := s.position()
		c, cancel := s.playerCtx()
		defer cancel()
		if err := s.player.Pause(c); err != nil {
			return &PlayerError{err}
		}
		s.pos = pos
		s.state = StatePaused
		s.expect(StatePaused)
		s.dirtyState = true
		s.publish()
		return nil
	})
}

// Stop stops playback and keeps the queue.
func (s *Session) Stop(ctx context.Context) error {
	return s.do(ctx, func() error {
		if err := s.requirePlayer(); err != nil {
			return err
		}
		s.expectStop = true
		c, cancel := s.playerCtx()
		defer cancel()
		if err := s.player.Stop(c); err != nil {
			return &PlayerError{err}
		}
		s.state = StateStopped
		s.pos = 0
		s.resumeOnReturn = false
		s.curURL, s.nextURL, s.nextPos = "", "", -1
		s.dirtyState = true
		s.publish()
		return nil
	})
}

// Next skips to the next track.
func (s *Session) Next(ctx context.Context) error {
	return s.do(ctx, func() error {
		np := s.nextPosition(true)
		if np < 0 {
			return ErrBadIndex
		}
		return s.moveTo(np)
	})
}

// Previous restarts the track, or goes to the previous one in its first 3 seconds.
func (s *Session) Previous(ctx context.Context) error {
	return s.do(ctx, func() error {
		if len(s.queue) == 0 {
			return ErrEmptyQueue
		}
		again := time.Since(s.restartedAt) < previousAgain
		s.restartedAt = time.Time{}
		if s.position() > previousRestarts && !again && s.player != nil && s.curURL != "" &&
			s.player.Capabilities().Seek {
			c, cancel := s.playerCtx()
			defer cancel()
			if err := s.player.Seek(c, 0); err != nil {
				return &PlayerError{err}
			}
			// As with Seek, the position waits for the player to restart, so a
			// second press counts from what is heard.
			if s.state == StatePlaying {
				s.holdPos(0)
			} else {
				s.setPos(0)
			}
			s.expPosUntil = time.Now().Add(commandGrace)
			if s.state == StatePlaying || s.state == StatePaused {
				s.expect(s.state)
			}
			s.restartedAt = time.Now()
			s.publish()
			return nil
		}
		pp := s.playableFrom(s.before(s.cur), s.before)
		if pp < 0 {
			// Nothing playable before: go to the first entry that is.
			pp = s.playableFrom(0, func(p int) int { return s.after(p, false) })
		}
		if pp < 0 {
			return s.stopNothingPlayable()
		}
		return s.moveTo(pp)
	})
}

// errNothingPlayable answers a play request when every entry it could start
// belongs to a switched-off music folder or is gone from the library.
var errNothingPlayable = fmt.Errorf("no entry in the queue can be played: %w", library.ErrNotFound)

// playFrom starts playing at pos, or at the first entry after it that can be
// played. When none can, playback stops as at the end of the queue.
func (s *Session) playFrom(pos int) error {
	np := s.playableFrom(pos, func(p int) int { return s.after(p, false) })
	if np < 0 {
		return s.stopNothingPlayable()
	}
	return s.load(np, true)
}

// stopNothingPlayable stops the player and the session when no entry can be
// played, and returns errNothingPlayable.
func (s *Session) stopNothingPlayable() error {
	if s.player != nil && s.curURL != "" && s.state != StateStopped {
		s.expectStop = true
		c, cancel := s.playerCtx()
		_ = s.player.Stop(c)
		cancel()
	}
	s.stopAtEnd()
	return errNothingPlayable
}

// moveTo makes pos current, starting it if the session is active.
func (s *Session) moveTo(pos int) error {
	active := s.player != nil && !s.detached &&
		(s.state == StatePlaying || s.state == StateLoading || s.state == StatePaused)
	if active {
		return s.load(pos, s.state != StatePaused)
	}
	s.cur = pos
	s.pos = 0
	s.curURL, s.nextURL, s.nextPos = "", "", -1
	s.dirtyState = true
	s.publish()
	return nil
}

// Seek jumps within the current track.
func (s *Session) Seek(ctx context.Context, pos time.Duration) error {
	return s.do(ctx, func() error {
		if err := s.requirePlayer(); err != nil {
			return err
		}
		if s.curURL == "" {
			// Nothing loaded (stopped, or restored after a restart): the next
			// Play loads the track at pos. The renderer may still hold our
			// stream from before and report its old position; ignore that.
			s.setPos(pos)
			s.pendingSeek = true
			s.dirtyState = true
			s.publish()
			return nil
		}
		if s.state == StatePaused && !s.player.Capabilities().StartAt {
			// Renderers can start playing when they seek (a WiiM Pro Plus does),
			// so the seek is sent with the next Play.
			s.setPos(pos)
			s.pendingSeek = true
			s.dirtyState = true
			s.publish()
			return nil
		}
		c, cancel := s.playerCtx()
		defer cancel()
		if err := s.player.Seek(c, pos); err != nil {
			return &PlayerError{err}
		}
		// While playing, hold the position until the renderer reports it;
		// renderers take a moment to rebuffer and may land a little off the target.
		if s.state == StatePlaying {
			s.holdPos(pos)
		} else {
			s.setPos(pos)
		}
		s.expPosUntil = time.Now().Add(commandGrace)
		// Renderers may report STOPPED or TRANSITIONING for a moment while seeking.
		if s.state == StatePlaying || s.state == StatePaused {
			s.expect(s.state)
		}
		s.publish()
		return nil
	})
}

// SetVolume sets the volume (0-100), capped by the device's max volume setting.
func (s *Session) SetVolume(ctx context.Context, pct int) error {
	return s.do(ctx, func() error {
		if err := s.requirePlayer(); err != nil {
			return err
		}
		pct = max(0, min(100, pct))
		if d, ok := s.svc.reg.Get(s.id); ok && d.Settings.MaxVolume > 0 {
			pct = min(pct, d.Settings.MaxVolume)
		}
		c, cancel := s.playerCtx()
		defer cancel()
		if err := s.player.SetVolume(c, pct); err != nil {
			return &PlayerError{err}
		}
		s.volume = pct
		s.expVol, s.expVolUntil = pct, time.Now().Add(commandGrace)
		s.publish()
		return nil
	})
}

// SetMute mutes or unmutes.
func (s *Session) SetMute(ctx context.Context, on bool) error {
	return s.do(ctx, func() error {
		if err := s.requirePlayer(); err != nil {
			return err
		}
		c, cancel := s.playerCtx()
		defer cancel()
		if err := s.player.SetMute(c, on); err != nil {
			return &PlayerError{err}
		}
		s.muted = on
		s.startMuted = false // the user's choice wins over a start mute
		s.expMute, s.expMuteUntil = on, time.Now().Add(commandGrace)
		s.publish()
		return nil
	})
}

// SetMode changes shuffle and/or repeat.
func (s *Session) SetMode(ctx context.Context, shuffle *bool, repeat *string) error {
	return s.do(ctx, func() error {
		if repeat != nil {
			switch *repeat {
			case RepeatOff, RepeatOne, RepeatAll:
				s.repeat = *repeat
			default:
				return fmt.Errorf("%w: repeat must be off, one or all", ErrBadIndex)
			}
		}
		if shuffle != nil && *shuffle != s.shuffle {
			s.shuffle = *shuffle
			if s.shuffle {
				s.shuffleUpcoming(s.cur + 1)
			} else {
				s.unshuffle()
			}
			s.queueChanged()
		}
		s.dirtyState = true
		s.preloadNext()
		s.publish()
		return nil
	})
}

// shuffleUpcoming shuffles queue[from:].
func (s *Session) shuffleUpcoming(from int) {
	from = max(from, 0)
	up := s.queue[from:]
	rand.Shuffle(len(up), func(i, j int) { up[i], up[j] = up[j], up[i] })
}

// unshuffle restores the original order and keeps the current track current.
func (s *Session) unshuffle() {
	var curItem *QueueItem
	if s.cur >= 0 && s.cur < len(s.queue) {
		it := s.queue[s.cur]
		curItem = &it
	}
	sort.SliceStable(s.queue, func(i, j int) bool { return s.queue[i].Orig < s.queue[j].Orig })
	if curItem != nil {
		for i, it := range s.queue {
			if it == *curItem {
				s.cur = i
				break
			}
		}
	}
	s.renumber()
}

func (s *Session) renumber() {
	for i := range s.queue {
		s.queue[i].Orig = i
	}
}

func (s *Session) maxOrig() int {
	m := -1
	for _, it := range s.queue {
		m = max(m, it.Orig)
	}
	return m
}

func (s *Session) queueChanged() {
	s.version++
	s.dirtyQueue = true
	s.dirtyState = true
	if s.svc.bus != nil {
		s.svc.bus.Publish(events.Event{
			Type: events.QueueChanged, Key: events.QueueChanged + ":" + s.id, Device: s.id,
			Data: map[string]any{"deviceId": s.id, "version": s.version},
		})
	}
}

// Enqueue adds tracks. With play set, playback starts at startIndex (replace) or
// at the first added track (append, next).
func (s *Session) Enqueue(ctx context.Context, ids []int64, mode string, play bool, startIndex int) error {
	return s.do(ctx, func() error {
		if len(ids) == 0 {
			return ErrEmptyQueue
		}
		var playAt int
		switch mode {
		case ModeReplace, "":
			playAt = s.replaceQueue(ids, play, startIndex)
		case ModeAppend:
			playAt = s.appendQueue(ids)
		case ModeNext:
			playAt = s.insertNext(ids)
		default:
			return fmt.Errorf("%w: mode must be replace, append or next", ErrBadIndex)
		}
		s.queueChanged()
		if play {
			if s.player == nil {
				s.publish()
				return ErrOffline
			}
			return s.playFrom(playAt)
		}
		s.preloadNext()
		s.publish()
		return nil
	})
}

// replaceQueue makes ids the queue, stopping the player unless play, and returns the start index.
func (s *Session) replaceQueue(ids []int64, play bool, startIndex int) int {
	if startIndex < 0 || startIndex >= len(ids) {
		startIndex = 0
	}
	if s.player != nil && (s.state == StatePlaying || s.state == StatePaused || s.state == StateLoading) &&
		!play {
		s.expectStop = true
		c, cancel := s.playerCtx()
		_ = s.player.Stop(c)
		cancel()
		s.state = StateStopped
	}
	s.queue = make([]QueueItem, len(ids))
	for i, id := range ids {
		s.queue[i] = QueueItem{TrackID: id, Orig: i}
	}
	if s.shuffle {
		s.queue[0], s.queue[startIndex] = s.queue[startIndex], s.queue[0]
		s.shuffleUpcoming(1)
		startIndex = 0
	}
	s.cur = startIndex
	s.pos = 0
	s.curURL, s.nextURL, s.nextPos = "", "", -1
	return startIndex
}

// appendQueue adds ids at the end of the queue and returns the index of the first.
func (s *Session) appendQueue(ids []int64) int {
	base := s.maxOrig() + 1
	at := len(s.queue)
	for i, id := range ids {
		s.queue = append(s.queue, QueueItem{TrackID: id, Orig: base + i})
	}
	if s.cur < 0 {
		s.cur = at
	}
	return at
}

// insertNext adds ids after the current entry and returns the index of the first.
func (s *Session) insertNext(ids []int64) int {
	at := s.cur + 1
	if s.cur < 0 {
		at = 0
	}
	items := make([]QueueItem, len(ids))
	base := s.maxOrig() + 1
	for i, id := range ids {
		items[i] = QueueItem{TrackID: id, Orig: base + i}
	}
	s.queue = slices.Insert(s.queue, at, items...)
	if !s.shuffle {
		s.renumber()
	}
	if s.cur < 0 {
		s.cur = 0
	}
	return at
}

// Move moves the item at from to to.
func (s *Session) Move(ctx context.Context, from, to int) error {
	return s.do(ctx, func() error {
		n := len(s.queue)
		if from < 0 || from >= n || to < 0 || to >= n {
			return ErrBadIndex
		}
		it := s.queue[from]
		s.queue = append(s.queue[:from], s.queue[from+1:]...)
		s.queue = append(s.queue[:to], append([]QueueItem{it}, s.queue[to:]...)...)
		switch {
		case s.cur == from:
			s.cur = to
		case from < s.cur && to >= s.cur:
			s.cur--
		case from > s.cur && to <= s.cur:
			s.cur++
		}
		if !s.shuffle {
			s.renumber()
		}
		s.queueChanged()
		s.preloadNext()
		s.publish()
		return nil
	})
}

// Remove deletes the items at the given positions.
func (s *Session) Remove(ctx context.Context, positions []int) error {
	return s.do(ctx, func() error {
		drop := map[int]bool{}
		for _, p := range positions {
			if p < 0 || p >= len(s.queue) {
				return ErrBadIndex
			}
			drop[p] = true
		}
		removedCurrent := drop[s.cur]
		s.queue, s.cur = keepItems(s.queue, s.cur, drop)
		if !s.shuffle {
			s.renumber()
		}
		s.queueChanged()
		if removedCurrent {
			if played, err := s.currentRemoved(); played {
				return err
			}
		}
		s.preloadNext()
		s.publish()
		return nil
	})
}

// keepItems drops items and returns the new cur; a dropped cur passes to the item that followed.
func keepItems(queue []QueueItem, cur int, drop map[int]bool) ([]QueueItem, int) {
	kept := make([]QueueItem, 0, len(queue))
	newCur := -1
	for i, it := range queue {
		if drop[i] {
			continue
		}
		if i == cur {
			newCur = len(kept)
		}
		kept = append(kept, it)
	}
	if drop[cur] {
		newCur = 0
		for i := range cur {
			if !drop[i] {
				newCur++
			}
		}
		if newCur >= len(kept) {
			newCur = len(kept) - 1
		}
	}
	return kept, newCur
}

// currentRemoved plays the new current entry if the player was playing, or stops;
// played means playFrom ran and its err is final.
func (s *Session) currentRemoved() (played bool, err error) {
	active := s.player != nil && (s.state == StatePlaying || s.state == StateLoading)
	if active && s.cur >= 0 {
		// The removal stands even when nothing left can be played;
		// playFrom has then stopped playback.
		if err := s.playFrom(s.cur); !errors.Is(err, errNothingPlayable) {
			return true, err
		}
		return true, nil
	}
	if s.player != nil && s.curURL != "" {
		s.expectStop = true
		c, cancel := s.playerCtx()
		_ = s.player.Stop(c)
		cancel()
	}
	s.state = StateStopped
	s.curURL, s.nextURL, s.nextPos = "", "", -1
	return false, nil
}

// Clear empties the queue and stops playback.
func (s *Session) Clear(ctx context.Context) error {
	return s.do(ctx, func() error {
		if s.player != nil && s.curURL != "" && s.state != StateStopped {
			s.expectStop = true
			c, cancel := s.playerCtx()
			_ = s.player.Stop(c)
			cancel()
		}
		s.queue = nil
		s.cur = -1
		s.state = StateStopped
		s.pos = 0
		s.curURL, s.nextURL, s.nextPos = "", "", -1
		s.queueChanged()
		s.publish()
		return nil
	})
}

// QueuePage is a page of queue items.
type QueuePage struct {
	Items   []QueueEntry `json:"items"`
	Next    *string      `json:"next"`
	Total   int          `json:"total"`
	Version int64        `json:"version"`
	Index   int          `json:"index"`
}

// QueueEntry is one queue row.
type QueueEntry struct {
	Position int           `json:"position"`
	Track    library.Track `json:"track"`
}

// Queue returns a page of the queue.
func (s *Session) Queue(ctx context.Context, offset, limit int) (QueuePage, error) {
	var ids []int64
	var total, cur int
	var version int64
	err := s.do(ctx, func() error {
		total = len(s.queue)
		cur = s.cur
		version = s.version
		end := min(offset+limit, total)
		for i := offset; i < end; i++ {
			ids = append(ids, s.queue[i].TrackID)
		}
		return nil
	})
	if err != nil {
		return QueuePage{}, err
	}
	page := QueuePage{Items: []QueueEntry{}, Total: total, Version: version, Index: cur}
	tracks, err := s.svc.lib.Tracks(ctx, uniqueIDs(ids))
	if err != nil {
		return QueuePage{}, err
	}
	byID := map[int64]library.Track{}
	for _, t := range tracks {
		byID[t.ID] = t
	}
	for i, id := range ids {
		t, ok := byID[id]
		if !ok {
			t = library.Track{ID: id, Title: "(missing track)"}
		}
		page.Items = append(page.Items, QueueEntry{Position: offset + i, Track: t})
	}
	if offset+len(ids) < total {
		c := library.EncodeCursor(offset + len(ids))
		page.Next = &c
	}
	return page, nil
}

// TrackIDs returns the whole queue, the current index and position.
func (s *Session) TrackIDs(ctx context.Context) (ids []int64, cur int, pos time.Duration, err error) {
	err = s.do(ctx, func() error {
		for _, it := range s.queue {
			ids = append(ids, it.TrackID)
		}
		cur = s.cur
		pos = s.position()
		return nil
	})
	return ids, cur, pos, err
}

func uniqueIDs(ids []int64) []int64 {
	seen := map[int64]bool{}
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// --- publishing and persistence ------------------------------------------------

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
