package slimproto

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/brassy/brassy/internal/playback"
	"github.com/brassy/brassy/internal/player/linkplay"
)

// IDPrefix prefixes the device id of Slimproto players, followed by the MAC address.
const IDPrefix = "slimproto:"

// Timings. Players report status every second while playing; the server asks for a
// report when they are idle, and drops a connection that stays silent.
var (
	statusInterval = 5 * time.Second
	readTimeout    = 35 * time.Second
	writeTimeout   = 5 * time.Second
	// A WiiM ignores a strm s sent right after it connects, so a start is resent
	// until the player acknowledges it, startRetry after it was last sent.
	startRetry    = 2 * time.Second
	startAttempts = 15
	// A WiiM's input mode is read every inputEvery while it has a stream of ours, from
	// inputGrace after the stream was sent: switching from another input to ours takes the
	// WiiM a few seconds, during which it still reports the other one.
	inputEvery   = 5 * time.Second
	inputGrace   = 10 * time.Second
	inputTimeout = 3 * time.Second
)

// track is a stream the player has been told to play.
type track struct {
	item   playback.StreamItem
	offset time.Duration // where the stream starts within the track
}

// Player is one connected Slimproto player.
type Player struct {
	id, name string
	addr     netip.Addr
	hello    *Hello
	log      zerolog.Logger
	seek     func(ctx context.Context, trackID int64, pos time.Duration) (SeekPoint, error)
	volumes  volumeStore

	wmu  sync.Mutex // serializes writes
	conn net.Conn

	mu       sync.Mutex
	cur      *track               // the stream playing (or loading)
	next     *playback.StreamItem // the next track, sent once the decoder is ready
	nextSent *track               // the next track, sent and buffering
	decoded  bool                 // the current stream is fully decoded (STMd)
	// nextDecoded is set when the next track, already sent, is fully decoded
	// before it starts: a short track can be, while the current one still plays.
	nextDecoded bool
	started     bool // the current stream has started playing (STMs)
	paused      bool
	stopped     bool
	ended       bool // the last track played out
	elapsed     time.Duration
	// skipElapsed ignores the first report after resuming, whose elapsed time
	// can include the pause.
	skipElapsed bool
	volume      int
	muted       bool
	// orphan is playback the player was already doing when it connected (after a
	// Brassy restart): it plays on from its buffer, and reports no stream of ours.
	orphan        bool
	orphanSeen    bool // one report seen; a second tells playing from paused
	orphanElapsed time.Duration
	orphanPaused  bool
	orphanDrained bool // its stream buffer was empty: it has decoded all it got
	// orphanNoLevels is set when the player reports no buffer sizes, as a WiiM Pro
	// Plus does. Such a player went silent when its stream was cut, while its elapsed
	// time ran on, so neither says what it played.
	orphanNoLevels bool
	// cont continues a track whose stream was cut by a restart: the rest of it,
	// sent as the next stream once the cut one is decoded, so it plays on without
	// a gap.
	cont      *track
	contFrame []byte
	frameAt   func(ctx context.Context, trackID int64, off int64) (int64, time.Duration, error)
	// pending is a start the player has not acknowledged yet.
	pending  []byte
	attempts int
	sentAt   time.Time // when pending was last sent
	lastErr  error

	// otherInput reads the name of the other input that owns the player, such as
	// Spotify Connect, or "" for none; nil for a player that can't tell. otherSource is
	// the last reading, and sentAt's stream is the one it applies to.
	otherInput  func(ctx context.Context) (string, error)
	otherSource string
	// inputChecked is set once a reading succeeded on this connection, and inputBusy
	// while one is out. inputTried is when the last reading started, so leftover
	// playback retries a failing one every inputEvery, not on every report.
	inputChecked, inputBusy bool
	inputTried              time.Time

	status chan playback.PlayerStatus
	done   chan struct{}
	closed bool
}

func newPlayer(conn net.Conn, h *Hello, name string, log zerolog.Logger) *Player {
	addr := netip.Addr{}
	if ap, err := netip.ParseAddrPort(conn.RemoteAddr().String()); err == nil {
		addr = ap.Addr().Unmap()
	}
	id := IDPrefix + strings.ToLower(h.MAC.String())
	p := &Player{
		id: id, name: name, addr: addr, hello: h, conn: conn, volume: 100, stopped: true,
		log:    log.With().Str("device", id).Logger(),
		status: make(chan playback.PlayerStatus, 32), done: make(chan struct{}),
	}
	// The Squeezelite client built into a WiiM keeps reporting our stream as playing
	// after Spotify Connect or another input takes the WiiM, though nothing of it is
	// heard. Only the WiiM's own API tells.
	if linkplay.Matches(h.Capabilities["Model"], h.Model()) && addr.IsValid() {
		lp := linkplay.New(addr.String())
		p.otherInput = func(ctx context.Context) (string, error) {
			st, err := lp.PlayerStatus(ctx)
			if err != nil {
				return "", err
			}
			return st.OtherSource(), nil
		}
	}
	return p
}

func (p *Player) ID() string { return p.id }

func (p *Player) Info() playback.PlayerInfo {
	return playback.PlayerInfo{
		ID: p.id, Name: p.name, Driver: "slimproto", Model: p.hello.Model(),
		Manufacturer: p.hello.Capabilities["Model"], Address: p.addr.String(),
	}
}

func (p *Player) Capabilities() playback.Capabilities {
	return playback.Capabilities{
		Formats: p.hello.Formats(), MaxSampleRate: p.hello.MaxSampleRate(),
		Gapless: true, Volume: true, Seek: true, StartAt: true,
	}
}

// send writes a frame to the player.
func (p *Player) send(op string, data []byte) error {
	p.logSent(op, data)
	p.wmu.Lock()
	defer p.wmu.Unlock()
	_ = p.conn.SetWriteDeadline(time.Now().Add(writeTimeout))
	if _, err := p.conn.Write(frame(op, data)); err != nil {
		return &playback.PlayerError{Err: err}
	}
	return nil
}

// logSent logs a command sent to the player: a start with what it asks for, and
// the status poll, sent every few seconds, only at trace level.
func (p *Player) logSent(op string, data []byte) {
	ev := p.log.Debug()
	if op == "strm" && len(data) >= 24 {
		if data[0] == cmdStatus {
			ev = p.log.Trace()
		}
		ev = ev.Str("command", string(data[0]))
		if path, rng := sentRequest(string(data[24:])); path != "" {
			ev = ev.Str("path", path).Str("range", rng)
		}
	}
	ev.Str("op", op).Msg("sent to player")
}

// sentRequest is the path, without the session token, and the Range of the HTTP
// request in a strm s, for the log.
func sentRequest(req string) (path, rng string) {
	lines := strings.Split(req, "\r\n")
	fields := strings.Fields(lines[0])
	if len(fields) < 2 {
		return "", ""
	}
	u, err := url.Parse(fields[1])
	if err != nil {
		return "", ""
	}
	q := u.Query()
	q.Del("s")
	path = u.Path
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	for _, l := range lines[1:] {
		if v, ok := strings.CutPrefix(l, "Range: "); ok {
			rng = v
		}
	}
	return path, rng
}

// startFrame builds the strm s that plays item from offset, and returns where
// playback will really start.
func (p *Player) startFrame(
	item playback.StreamItem,
	offset time.Duration,
	autostart bool,
) ([]byte, time.Duration, error) {
	format, fields, err := streamFormat(item)
	if err != nil {
		return nil, 0, err
	}
	if c := announced(format, fields); c != "" && p.hello != nil && !slices.Contains(p.hello.Codecs, c) {
		return nil, 0, fmt.Errorf("slimproto: the player does not play %s (%q)", item.Codec, c)
	}
	var (
		pt    SeekPoint
		exact bool
	)
	// WAV and AIFF always start past the header, with the format in the strm
	// fields, as players such as the WiiM's do not read the header themselves; an
	// M4A file that keeps its index after the audio starts with a rebuilt head.
	if (offset > 0 || format == 'p' || isMP4(format, fields)) && p.seek != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		sp, err := p.seek(ctx, item.TrackID, offset)
		cancel()
		if err == nil && sp.PCM != nil {
			_, err = sp.PCM.fields()
		}
		if err == nil {
			pt, offset, exact = sp, sp.At, true
		} else {
			p.log.Debug().Err(err).Int64("track", item.TrackID).Dur("at", offset).Msg("exact start unavailable")
		}
	}
	switch {
	case exact || offset <= 0:
	case resyncs(format, fields) && item.Duration > 0 && item.Meta.Size > 0:
		// Estimated from the position; decoders such as FLAC's find the next
		// frame from there, a few seconds off with a variable bitrate.
		pt.Offset = int64(float64(item.Meta.Size) * float64(offset) / float64(item.Duration))
	default:
		// Bytes from the middle of a WAV, AIFF, Ogg or M4A file without their
		// header or index decode as noise or not at all: play from the beginning.
		p.log.Debug().
			Int64("track", item.TrackID).
			Str("mime", item.MIME).
			Msg("cannot seek in this stream; starting it from the beginning")
		offset = 0
	}
	f, err := streamFrame(item, pt, autostart)
	return f, offset, err
}

// streamFrame builds the strm s that plays item from pt: from its byte offset up to
// its end, with its PCM format in the strm fields, or as the stream pt.Query asks
// the stream handler for.
func streamFrame(item playback.StreamItem, pt SeekPoint, autostart bool) ([]byte, error) {
	format, fields, err := streamFormat(item)
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(item.URL)
	if err != nil {
		return nil, err
	}
	server, err := netip.ParseAddrPort(u.Host)
	if err != nil {
		return nil, fmt.Errorf("slimproto: stream URL host %q: %w", u.Host, err)
	}
	auto := byte('0')
	if autostart {
		auto = '1'
	}
	from, end := pt.Offset, pt.End
	if len(pt.Query) > 0 {
		// The stream handler builds the stream from the position on.
		q := u.Query()
		maps.Copy(q, pt.Query)
		u.RawQuery = q.Encode()
		from, end = 0, 0
	}
	if pt.PCM != nil {
		if fields, err = pt.PCM.fields(); err != nil {
			return nil, err
		}
	}
	b := strm(cmdStart, auto, format, replayGain(item.Gain), server, httpRequest(u.RequestURI(), from, end))
	copy(b[3:7], fields[:])
	return b, nil
}

// start stops whatever plays and starts cur, resending until the player confirms.
func (p *Player) start(item playback.StreamItem, offset time.Duration, autoplay bool) error {
	f, offset, err := p.startFrame(item, offset, autoplay)
	if err != nil {
		return err
	}
	p.mu.Lock()
	p.cur = &track{item: item, offset: offset}
	p.orphan, p.orphanSeen = false, false
	p.cont, p.contFrame = nil, nil
	p.nextSent = nil
	p.decoded, p.nextDecoded, p.started, p.ended, p.stopped = false, false, false, false, false
	p.paused = !autoplay
	p.elapsed = 0
	p.pending, p.attempts, p.sentAt = f, 1, time.Now()
	p.lastErr = nil
	p.otherSource = ""
	p.mu.Unlock()
	if err := p.send("strm", strm(cmdStop, '0', 'f', 0, netip.AddrPort{}, "")); err != nil {
		return err
	}
	if err := p.send("strm", f); err != nil {
		return err
	}
	p.report()
	return nil
}

func (p *Player) Load(_ context.Context, item playback.StreamItem, autoplay bool) error {
	p.mu.Lock()
	p.next, p.cont, p.contFrame = nil, nil, nil
	orphan := p.cur == nil && p.orphan && !p.orphanPaused
	p.mu.Unlock()
	if orphan && autoplay {
		err := p.continueOrphan(item)
		if err == nil {
			return nil
		}
		p.log.Info().Err(err).Msg("cannot continue the stream from before the restart; starting it again")
	}
	return p.start(item, item.StartAt, autoplay)
}

// continueOrphan takes over playback the player kept going from before a restart.
// It plays on from its buffer. If the stream it was fetching was cut off, the rest of
// the track follows as the next stream, from the frame the cut came in, without a
// gap; if the track had been sent whole, nothing needs to follow but the next track.
func (p *Player) continueOrphan(item playback.StreamItem) error {
	p.mu.Lock()
	noLevels := p.orphanNoLevels
	p.mu.Unlock()
	if noLevels {
		return errors.New("the player reports no buffer levels and went silent when its stream was cut")
	}
	if p.volumes == nil {
		return errors.New("no record of the streams sent")
	}
	// Brassy recorded how far the last stream to this player got; the player's own
	// counters cover only its current stream, which may not be the one that was cut.
	d, ok := p.volumes.LastDelivered(p.id)
	if !ok || d.TrackID != item.TrackID {
		return errors.New("the last stream sent before the restart was for another track")
	}
	if !d.Complete && p.seek != nil {
		// A WAV, AIFF or rebuilt M4A stream stops where the audio ends, before
		// any tags or index after it.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		pt, err := p.seek(ctx, item.TrackID, 0)
		cancel()
		if err == nil && pt.AudioEnd > 0 && d.End >= pt.AudioEnd {
			d.Complete = true
		}
	}
	p.mu.Lock()
	elapsed, drained := p.orphanElapsed, p.orphanDrained
	p.mu.Unlock()
	// The position comes from the session (its saved one, or the player's elapsed
	// time); the player's elapsed time moves it on from here.
	cur := &track{item: item, offset: max(0, item.StartAt-elapsed)}
	var cont *track
	var f []byte
	if !d.Complete {
		if p.frameAt == nil {
			return errors.New("no frame lookup")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		off, at, err := p.frameAt(ctx, item.TrackID, d.End)
		cancel()
		if err != nil {
			return err
		}
		// The cut must be ahead of what plays, by no more than the player buffers.
		if at+2*time.Second < item.StartAt || at > item.StartAt+5*time.Minute {
			return fmt.Errorf("the stream before the restart ends at %v, while %v plays", at, item.StartAt)
		}
		if f, err = streamFrame(item, SeekPoint{Offset: off}, true); err != nil {
			return err
		}
		cont = &track{item: item, offset: at}
		p.log.Info().Dur("from", at).Int64("byte", off).Msg("continuing the stream from before the restart")
	} else {
		p.log.Info().Msg("the playing track was sent whole before the restart; taking it over")
	}
	p.mu.Lock()
	p.cur, p.nextSent = cur, nil
	p.decoded, p.nextDecoded, p.ended, p.stopped, p.paused = false, false, false, false, false
	p.started, p.elapsed = true, elapsed
	p.orphan, p.orphanSeen = false, false
	p.pending, p.lastErr = nil, nil
	p.cont, p.contFrame = cont, f
	// A drained stream buffer means the decoder has had all it got: no STMd will
	// come for it, so what follows can be sent at once.
	p.decoded = drained
	p.mu.Unlock()
	if drained {
		if err := p.sendNext(); err != nil {
			return err
		}
	}
	p.report()
	return nil
}

func (p *Player) SetNext(_ context.Context, item *playback.StreamItem) error {
	p.mu.Lock()
	if item == nil {
		p.next = nil
		p.mu.Unlock()
		return nil
	}
	if p.nextSent != nil && p.nextSent.item.URL == item.URL {
		p.mu.Unlock()
		return nil
	}
	it := *item
	p.next = &it
	ready := p.decoded && p.nextSent == nil
	p.mu.Unlock()
	if ready {
		return p.sendNext()
	}
	return nil
}

// A next track that was already sent cannot be taken back: SetNext(nil) only
// clears one that is still waiting for the decoder.

// sendNext sends the next track once the current one is fully decoded, so the
// player starts it right after the current one (gapless). While another input owns
// the player it sends nothing, as a next stream would take the player back.
func (p *Player) sendNext() error {
	p.mu.Lock()
	if p.otherSource != "" {
		p.mu.Unlock()
		return nil
	}
	if p.cont != nil && p.nextSent == nil {
		cont, f := p.cont, p.contFrame
		p.cont, p.contFrame = nil, nil
		p.nextSent = cont
		p.mu.Unlock()
		return p.send("strm", f)
	}
	if p.next == nil || p.nextSent != nil {
		p.mu.Unlock()
		return nil
	}
	item := *p.next
	p.next = nil
	p.nextSent = &track{item: item}
	p.mu.Unlock()
	f, _, err := p.startFrame(item, 0, true)
	if err != nil {
		p.mu.Lock()
		p.nextSent = nil
		p.mu.Unlock()
		return err
	}
	p.log.Debug().Str("url", item.URL).Msg("sending next track")
	return p.send("strm", f)
}

func (p *Player) Play(context.Context) error {
	p.mu.Lock()
	cur, stopped := p.cur, p.stopped
	p.mu.Unlock()
	if cur == nil {
		return playback.ErrEmptyQueue
	}
	if stopped {
		return p.start(cur.item, cur.offset+p.position(), true)
	}
	return p.send("strm", strm(cmdUnpause, '0', 'f', 0, netip.AddrPort{}, ""))
}

func (p *Player) Pause(context.Context) error {
	return p.send("strm", strm(cmdPause, '0', 'f', 0, netip.AddrPort{}, ""))
}

func (p *Player) Stop(context.Context) error {
	p.mu.Lock()
	p.stopped, p.paused, p.pending = true, false, nil
	p.ended = false // an end not reported yet must not start the next track after a stop
	p.next, p.nextSent, p.cont, p.contFrame = nil, nil, nil, nil
	p.mu.Unlock()
	err := p.send("strm", strm(cmdStop, '0', 'f', 0, netip.AddrPort{}, ""))
	p.report()
	return err
}

func (p *Player) Seek(_ context.Context, pos time.Duration) error {
	p.mu.Lock()
	cur, paused := p.cur, p.paused
	// A next track already sent is dropped by the restart; send it again later.
	if p.nextSent != nil && p.next == nil {
		it := p.nextSent.item
		p.next = &it
	}
	p.mu.Unlock()
	if cur == nil {
		return playback.ErrEmptyQueue
	}
	return p.start(cur.item, pos, !paused)
}

func (p *Player) SetVolume(_ context.Context, pct int) error {
	p.mu.Lock()
	p.volume = max(0, min(pct, 100))
	vol := p.volume
	gain := volumeGain(vol)
	if p.muted {
		gain = 0
	}
	p.mu.Unlock()
	err := p.send("audg", audg(gain))
	if p.volumes != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if serr := p.volumes.SaveVolume(ctx, p.id, vol); serr != nil {
			p.log.Warn().Err(serr).Msg("save volume")
		}
		cancel()
	}
	p.report()
	return err
}

func (p *Player) SetMute(_ context.Context, on bool) error {
	p.mu.Lock()
	p.muted = on
	gain := volumeGain(p.volume)
	if on {
		gain = 0
	}
	p.mu.Unlock()
	err := p.send("audg", audg(gain))
	p.report()
	return err
}

func (p *Player) Status() <-chan playback.PlayerStatus { return p.status }

// position is the elapsed time of the current stream.
func (p *Player) position() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.elapsed
}

// handleStat updates the state from a STAT report and passes it on.
// trackOrphanLocked follows what the player plays when nothing started on this connection, and
// reports whether its input should be checked. The caller holds p.mu.
func (p *Player) trackOrphanLocked(s *Stat) (checkInput bool) {
	active := s.OutputFullness > 0 || s.BufferFullness > 0
	el := time.Duration(s.ElapsedMS) * time.Millisecond
	switch {
	case !active:
		p.orphan, p.orphanSeen = false, false
	case p.orphanSeen && p.otherInput != nil && (!p.inputChecked || p.otherSource != ""):
		// A WiiM's Squeezelite client that reconnects while Spotify Connect plays
		// on it reports playing too: not ours until its input says so, as a start
		// of ours would take the WiiM back.
		checkInput = !p.inputChecked && time.Since(p.inputTried) >= inputEvery
	case p.orphanSeen:
		// Elapsed time that moves means playing; it stands still while paused.
		p.orphan, p.orphanPaused = true, el == p.orphanElapsed
	}
	if active {
		p.orphanSeen, p.orphanElapsed = true, el
		p.orphanDrained = s.BufferSize > 0 && s.BufferFullness == 0
		p.orphanNoLevels = s.BufferSize == 0
	}
	return checkInput
}

func (p *Player) handleStat(s *Stat) {
	var sendNext, checkInput bool
	p.mu.Lock()
	switch s.Event {
	case "STMc", "STMe", "STMh", "STMl":
		p.pending = nil // the player took the start
	case "STMs":
		p.pending = nil
		if p.nextSent != nil {
			// The next track has started: the gapless switch.
			p.cur, p.nextSent = p.nextSent, nil
			p.decoded, p.nextDecoded = p.nextDecoded, false
			p.elapsed = 0
		}
		p.started, p.stopped, p.ended = true, false, false
	case "STMd":
		// The decoder works ahead: once the next track is sent, its STMd can come
		// before it starts.
		if p.nextSent != nil {
			p.nextDecoded = true
		} else {
			p.decoded = true
			sendNext = p.next != nil || p.cont != nil
		}
	case "STMp":
		p.paused = true
	case "STMr":
		p.paused = false
		p.skipElapsed = true
	case "STMu":
		// Output underrun with nothing more to play: the end of the last track.
		if p.nextSent == nil && p.started && !p.stopped {
			p.ended, p.stopped = true, true
		}
	case "STMn":
		p.lastErr = errors.New("the player cannot decode this stream")
		p.pending = nil
		p.stopped = true
	}
	if p.cur == nil && s.Event == "STMt" {
		checkInput = p.trackOrphanLocked(s)
	}
	if s.Event == "STMt" || s.Event == "STMs" || s.Event == "STMp" || s.Event == "STMr" || s.Event == "STMu" {
		switch {
		case p.skipElapsed && s.Event == "STMt":
			p.skipElapsed = false
		case p.started && !p.stopped:
			p.elapsed = time.Duration(s.ElapsedMS) * time.Millisecond
		}
	}
	p.mu.Unlock()
	if checkInput {
		go p.checkInput()
	}
	if sendNext {
		if err := p.sendNext(); err != nil {
			p.log.Warn().Err(err).Msg("send next track")
		}
	}
	p.report()
}

// retryStart resends a start the player has not acknowledged within startRetry of
// its last sending.
func (p *Player) retryStart() {
	p.mu.Lock()
	f := p.pending
	if f == nil || time.Since(p.sentAt) < startRetry {
		p.mu.Unlock()
		return
	}
	if p.attempts >= startAttempts {
		p.pending = nil
		p.stopped = true
		p.lastErr = errors.New("the player did not start the stream")
		p.mu.Unlock()
		p.report()
		return
	}
	p.attempts++
	p.sentAt = time.Now()
	n := p.attempts
	p.mu.Unlock()
	p.log.Debug().Int("attempt", n).Msg("start not acknowledged; sending it again")
	_ = p.send("strm", f)
}

// checkInput reads which input owns the player, while it has a stream of ours that was
// sent at least inputGrace ago or reports playback left over from before it connected,
// and reports a change.
func (p *Player) checkInput() {
	p.mu.Lock()
	ours := p.cur != nil && !p.stopped && time.Since(p.sentAt) >= inputGrace
	leftover := p.cur == nil && p.orphanSeen
	due := p.otherInput != nil && !p.inputBusy && (ours || leftover)
	sent := p.sentAt
	if due {
		p.inputBusy, p.inputTried = true, time.Now()
	}
	p.mu.Unlock()
	if !due {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), inputTimeout)
	defer cancel()
	src, err := p.otherInput(ctx)
	p.mu.Lock()
	p.inputBusy = false
	if err != nil {
		p.mu.Unlock()
		p.log.Debug().Err(err).Msg("read the input mode")
		return
	}
	// A stream sent while reading is the player's again.
	fresh := p.sentAt.Equal(sent)
	p.inputChecked = p.inputChecked || fresh
	changed := fresh && src != p.otherSource
	if changed {
		p.otherSource = src
	}
	p.mu.Unlock()
	if changed {
		if src != "" {
			p.log.Info().Str("input", src).Msg("another input took the player")
		}
		p.report()
	}
}

// report sends the current status to the session.
func (p *Player) report() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	select {
	case p.status <- p.statusLocked():
		p.ended = false
	default: // the session is busy; the next report follows within statusInterval
	}
}

// nowPlaying returns the player's status and the track it plays, if any.
func (p *Player) nowPlaying() (playback.PlayerStatus, *playback.StreamItem) {
	p.mu.Lock()
	defer p.mu.Unlock()
	st := p.statusLocked()
	if p.cur == nil {
		return st, nil
	}
	item := p.cur.item
	return st, &item
}

// statusLocked builds the player's status; p.mu must be held.
func (p *Player) statusLocked() playback.PlayerStatus {
	st := playback.PlayerStatus{Volume: p.volume, Muted: p.muted, Err: p.lastErr, Ended: p.ended}
	if p.otherSource != "" {
		// Our stream is not what the player plays, whatever its reports say.
		st.State, st.Detached = playback.StateStopped, true
		return st
	}
	switch {
	case p.cur == nil && p.orphan:
		// Playing from before this connection; the session decides what it was.
		st.State = playback.StatePlaying
		if p.orphanPaused {
			st.State = playback.StatePaused
		}
		st.Position = p.orphanElapsed
		if p.orphanNoLevels {
			// Its elapsed time counts the silence since the stream was cut: the
			// session's saved position is where the sound stopped.
			st.Position = 0
		}
	case p.cur == nil || p.stopped:
		st.State = playback.StateStopped
	case !p.started:
		st.State = playback.StateLoading
	case p.paused:
		st.State = playback.StatePaused
	default:
		st.State = playback.StatePlaying
	}
	if p.cur != nil {
		st.URI = p.cur.item.URL
		st.Duration = p.cur.item.Duration
		st.Position = p.cur.offset + p.elapsed
		if st.Duration > 0 && st.Position > st.Duration {
			st.Position = st.Duration
		}
	}
	return st
}

// Close disconnects the player.
func (p *Player) Close() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	close(p.status)
	close(p.done)
	p.mu.Unlock()
	return p.conn.Close()
}
