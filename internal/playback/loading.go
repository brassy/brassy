package playback

import (
	"context"
	"fmt"
	"time"

	"github.com/brassy/brassy/internal/library"
)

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
