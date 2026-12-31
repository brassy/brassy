package playback

import (
	"time"
)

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
