package playback

import (
	"context"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"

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

// stopPlayer stops the player, marking the STOPPED report that follows as expected.
func (s *Session) stopPlayer() error {
	s.expectStop = true
	c, cancel := s.playerCtx()
	defer cancel()
	return s.player.Stop(c)
}

// clearStream forgets the loaded and preloaded streams.
func (s *Session) clearStream() {
	s.curURL, s.nextURL, s.nextPos = "", "", -1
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
	s.clearStream()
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
		if err := s.stopPlayer(); err != nil {
			return &PlayerError{err}
		}
		s.state = StateStopped
		s.pos = 0
		s.resumeOnReturn = false
		s.clearStream()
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
		_ = s.stopPlayer()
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
	s.clearStream()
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
