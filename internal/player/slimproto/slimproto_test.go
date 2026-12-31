package slimproto

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/brassy/brassy/internal/playback"
	"github.com/brassy/brassy/internal/store"
)

// helo builds a HELO like a WiiM's: device 12, a MAC, zero UUID and the rest, then capabilities.
func helo(mac net.HardwareAddr, caps string) []byte {
	b := make([]byte, 36+len(caps))
	b[0] = 12
	copy(b[2:8], mac)
	binary.BigEndian.PutUint16(b[24:26], 0x4000)
	copy(b[36:], caps)
	return b
}

const wiimCaps = "Model=squeezelite,AccuratePlayPoints=1,HasDigitalOut=1,Firmware=v1.9.9,ModelName=Test Player," +
	"MaxSampleRate=192000,alc,aac,ogg,ogf,flc,aif,pcm,mp3"

// stat builds a 53-byte STAT.
func stat(event string, elapsedMS uint32) []byte {
	b := make([]byte, 53)
	copy(b, event)
	binary.BigEndian.PutUint32(b[37:41], elapsedMS/1000)
	binary.BigEndian.PutUint32(b[43:47], elapsedMS)
	return b
}

func clientFrame(op string, data []byte) []byte {
	out := make([]byte, 8, 8+len(data))
	copy(out, op)
	binary.BigEndian.PutUint32(out[4:], uint32(len(data)))
	return append(out, data...)
}

func TestProto(t *testing.T) {
	mac := net.HardwareAddr{0x02, 0, 0, 0, 0, 0x01}
	h, err := parseHello(helo(mac, wiimCaps))
	if err != nil {
		t.Fatal(err)
	}
	if h.MAC.String() != "02:00:00:00:00:01" || h.Model() != "Test Player" || h.MaxSampleRate() != 192000 {
		t.Errorf("hello: %+v", h)
	}
	if f := strings.Join(h.Formats(), ","); !strings.Contains(f, "audio/flac") || !strings.Contains(f, "audio/mp4") {
		t.Errorf("formats: %s", f)
	}

	s, err := parseStat(stat("STMt", 12345))
	if err != nil || s.Event != "STMt" || s.ElapsedMS != 12345 {
		t.Errorf("stat: %+v %v", s, err)
	}
	// Older players send no millisecond field.
	if s, _ := parseStat(stat("STMt", 7000)[:41]); s.ElapsedMS != 7000 {
		t.Errorf("seconds-only stat: %d", s.ElapsedMS)
	}

	values := map[string]string{"NAME": "Brassy", "IPAD": "192.168.1.10", "JSON": "8080", "VERS": "1.0", "UUID": "u"}
	if got := string(
		discoveryReply([]byte("e"), values),
	); got != "ENAME\x06BrassyIPAD\x0c192.168.1.10JSON\x048080VERS\x031.0UUID\x01u" {
		t.Errorf("bare discovery: %q", got)
	}
	if got := string(discoveryReply([]byte("eNAME\x00JSON\x00"), values)); got != "ENAME\x06BrassyJSON\x048080" {
		t.Errorf("tagged discovery: %q", got)
	}
	if discoveryReply([]byte("d"), values) != nil {
		t.Error("unknown discovery answered")
	}

	b := strm(cmdStart, '1', 'f', 0, netip.MustParseAddrPort("192.168.1.10:8080"), httpRequest("/stream/1?s=a", 500, 0))
	if b[0] != 's' || b[1] != '1' || b[2] != 'f' || binary.BigEndian.Uint16(b[18:20]) != 8080 ||
		!bytes.Equal(b[20:24], []byte{192, 168, 1, 10}) ||
		string(b[24:]) != "GET /stream/1?s=a HTTP/1.0\r\nRange: bytes=500-\r\n\r\n" {
		t.Errorf("strm: %q", b)
	}
	if replayGain(0) != 0 || replayGain(1) != 65536 || replayGain(0.5) != 32768 || replayGain(100) != 16*65536 {
		t.Error("replay gain encoding")
	}
	item := playback.StreamItem{TrackID: 1, URL: "http://192.168.1.10:8080/stream/1", MIME: "audio/flac", Gain: 0.5}
	if f, err := streamFrame(item, SeekPoint{}, true); err != nil || binary.BigEndian.Uint32(f[14:18]) != 32768 {
		t.Errorf("strm s replay gain: %x, %v", f, err)
	}
	if volumeGain(0) != 0 || volumeGain(100) != 1 || !(volumeGain(50) > volumeGain(10) && volumeGain(50) < 1) {
		t.Error("volume curve")
	}
	if g := audg(0.5); binary.BigEndian.Uint32(g[10:14]) != 32768 || g[8] != 1 {
		t.Errorf("audg: %x", g)
	}
	if _, err := formatByte("audio/mp4"); err == nil {
		t.Error("mp4 has no stream format yet")
	}
}

// fakePlayer is a Squeezebox-protocol client that records what the server sends.
type fakePlayer struct {
	t      *testing.T
	conn   net.Conn
	frames chan received
}

type received struct {
	op   string
	data []byte
}

func dialFake(t *testing.T, addr net.Addr, mac net.HardwareAddr) *fakePlayer {
	t.Helper()
	c, err := net.Dial("tcp", addr.String())
	if err != nil {
		t.Fatal(err)
	}
	f := &fakePlayer{t: t, conn: c, frames: make(chan received, 64)}
	go func() {
		r := bufio.NewReader(c)
		for {
			var n [2]byte
			if _, err := io.ReadFull(r, n[:]); err != nil {
				close(f.frames)
				return
			}
			body := make([]byte, binary.BigEndian.Uint16(n[:]))
			if _, err := io.ReadFull(r, body); err != nil {
				close(f.frames)
				return
			}
			op := string(body[:4])
			if op == "strm" && body[4] == cmdStatus {
				continue // keep-alives
			}
			f.frames <- received{op: op, data: body[4:]}
		}
	}()
	f.send("HELO", helo(mac, wiimCaps))
	return f
}

func (f *fakePlayer) send(op string, data []byte) {
	f.t.Helper()
	if _, err := f.conn.Write(clientFrame(op, data)); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fakePlayer) event(ev string, elapsedMS uint32) { f.send("STAT", stat(ev, elapsedMS)) }

// expect waits for the next frame with op (and strm command, if cmd != 0).
func (f *fakePlayer) expect(op string, cmd byte) received {
	f.t.Helper()
	timeout := time.After(3 * time.Second)
	for {
		select {
		case fr, ok := <-f.frames:
			if !ok {
				f.t.Fatalf("connection closed waiting for %s %c", op, cmd)
			}
			if fr.op == op && (cmd == 0 || fr.data[0] == cmd) {
				return fr
			}
		case <-timeout:
			f.t.Fatalf("no %s %c", op, cmd)
		}
	}
}

// waitStatus reads statuses until ok accepts one.
func waitStatus(
	t *testing.T,
	ch <-chan playback.PlayerStatus,
	what string,
	ok func(playback.PlayerStatus) bool,
) playback.PlayerStatus {
	t.Helper()
	timeout := time.After(3 * time.Second)
	for {
		select {
		case st, open := <-ch:
			if !open {
				t.Fatalf("status closed waiting for %s", what)
			}
			if ok(st) {
				return st
			}
		case <-timeout:
			t.Fatalf("no status: %s", what)
		}
	}
}

// Retry quickly in tests; set before any server goroutine reads it.
func init() { startRetry = 50 * time.Millisecond }

func TestPlayer(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	reg := playback.NewRegistry(db, nil, zerolog.Nop())
	online := make(chan playback.Player, 1)
	reg.OnChange(func(_ string, p playback.Player) {
		if p != nil {
			online <- p
		}
	})
	srv := New(Options{
		Log: zerolog.Nop(), Registry: reg, ListenAddr: "127.0.0.1:0", Version: "test",
		// Track 3 seeks exactly, to the frame starting at 9.5 s; others are estimated.
		Seek: func(_ context.Context, id int64, _ time.Duration) (SeekPoint, error) {
			if id == 3 {
				return SeekPoint{Offset: 777, At: 9500 * time.Millisecond}, nil
			}
			return SeekPoint{}, errors.New("not FLAC")
		},
	})
	go func() { _ = srv.Run(ctx) }()
	for srv.Addr() == nil {
		time.Sleep(10 * time.Millisecond)
	}

	f := dialFake(t, srv.Addr(), net.HardwareAddr{0x02, 0, 0, 0, 0, 0x01})
	f.expect("audg", 0) // full volume on connect
	var p playback.Player
	select {
	case p = <-online:
	case <-time.After(3 * time.Second):
		t.Fatal("player did not come online")
	}
	info := p.Info()
	if info.ID != "slimproto:02:00:00:00:00:01" || info.Name != "Test Player" || info.Driver != "slimproto" {
		t.Errorf("info: %+v", info)
	}
	caps := p.Capabilities()
	if !caps.Gapless || !caps.Seek || !caps.StartAt || caps.MaxSampleRate != 192000 {
		t.Errorf("capabilities: %+v", caps)
	}

	one := playback.StreamItem{
		TrackID: 1, URL: "http://192.168.1.10:8080/stream/1?s=tok&n=1", MIME: "audio/flac",
		Duration: 60 * time.Second, Meta: playback.TrackMeta{Size: 6000},
	}
	two := playback.StreamItem{
		TrackID: 2, URL: "http://192.168.1.10:8080/stream/2?s=tok&n=2", MIME: "audio/flac",
		Duration: 20 * time.Second, Meta: playback.TrackMeta{Size: 2000},
	}

	// Load: stop, then start; the start is sent again until the player takes it.
	if err := p.Load(ctx, one, true); err != nil {
		t.Fatal(err)
	}
	f.expect("strm", cmdStop)
	first := f.expect("strm", cmdStart)
	if got := string(first.data[24:]); got != "GET /stream/1?s=tok&n=1 HTTP/1.0\r\n\r\n" {
		t.Errorf("request: %q", got)
	}
	if first.data[1] != '1' || binary.BigEndian.Uint16(first.data[18:20]) != 8080 {
		t.Errorf("start: %q", first.data)
	}
	f.expect("strm", cmdStart) // the retry, as a WiiM ignores the first one
	f.event("STMf", 0)
	f.event("STMc", 0)
	f.event("STMs", 0)
	waitStatus(t, p.Status(), "playing", func(s playback.PlayerStatus) bool {
		return s.State == playback.StatePlaying && s.URI == one.URL
	})
	f.event("STMt", 5000)
	waitStatus(t, p.Status(), "position 5 s", func(s playback.PlayerStatus) bool { return s.Position == 5*time.Second })

	// Gapless: the next track is held until the decoder is ready, then sent.
	if err := p.SetNext(ctx, &two); err != nil {
		t.Fatal(err)
	}
	select {
	case fr := <-f.frames:
		t.Fatalf("next track sent before STMd: %s %q", fr.op, fr.data)
	case <-time.After(100 * time.Millisecond):
	}
	f.event("STMd", 40000)
	if got := string(f.expect("strm", cmdStart).data[24:]); !strings.HasPrefix(got, "GET /stream/2?") {
		t.Errorf("next request: %q", got)
	}
	// A short next track is fully decoded before it starts; at the switch the
	// track after it is sent at once, as no further STMd will come.
	f.event("STMd", 45000)
	f.event("STMs", 0)
	waitStatus(t, p.Status(), "track two", func(s playback.PlayerStatus) bool {
		return s.URI == two.URL && s.State == playback.StatePlaying && s.Position == 0
	})
	three := one
	three.TrackID, three.URL = 3, "http://192.168.1.10:8080/stream/3?s=tok&n=3"
	if err := p.SetNext(ctx, &three); err != nil {
		t.Fatal(err)
	}
	if got := string(f.expect("strm", cmdStart).data[24:]); !strings.HasPrefix(got, "GET /stream/3?") {
		t.Errorf("track after a decoded next: %q", got)
	}
	f.event("STMs", 0)
	waitStatus(t, p.Status(), "track three", func(s playback.PlayerStatus) bool { return s.URI == three.URL })

	// Pause and resume; the first report after resuming counts the pause, and is ignored.
	f.event("STMt", 3000)
	if err := p.Pause(ctx); err != nil {
		t.Fatal(err)
	}
	f.expect("strm", cmdPause)
	f.event("STMp", 3000)
	waitStatus(t, p.Status(), "paused", func(s playback.PlayerStatus) bool { return s.State == playback.StatePaused })
	if err := p.Play(ctx); err != nil {
		t.Fatal(err)
	}
	f.expect("strm", cmdUnpause)
	f.event("STMr", 3000)
	f.event("STMt", 9000) // includes a 5 s pause
	f.event("STMt", 4000)
	st := waitStatus(t, p.Status(), "position after resume", func(s playback.PlayerStatus) bool {
		return s.State == playback.StatePlaying && s.Position != 3*time.Second
	})
	if st.Position != 4*time.Second {
		t.Errorf("position after resume: %v (the inflated report was used)", st.Position)
	}

	// Seek restarts the stream at the exact frame's byte offset, and the position
	// counts from that frame's time.
	if err := p.Seek(ctx, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	f.expect("strm", cmdStop)
	if got := string(f.expect("strm", cmdStart).data[24:]); !strings.Contains(got, "Range: bytes=777-") {
		t.Errorf("seek request: %q", got)
	}
	f.event("STMc", 0)
	f.event("STMs", 0)
	f.event("STMt", 2000)
	waitStatus(
		t,
		p.Status(),
		"position after seek",
		func(s playback.PlayerStatus) bool { return s.Position == 11500*time.Millisecond },
	)

	// Volume is sent as gain.
	if err := p.SetVolume(ctx, 50); err != nil {
		t.Fatal(err)
	}
	g := f.expect("audg", 0)
	if got := binary.BigEndian.Uint32(g.data[10:14]); got != uint32(volumeGain(50)*65536+0.5) {
		t.Errorf("gain: %d", got)
	}

	// The end of the last track.
	f.event("STMd", 20000)
	f.event("STMu", 20000)
	waitStatus(
		t,
		p.Status(),
		"ended",
		func(s playback.PlayerStatus) bool { return s.Ended && s.State == playback.StateStopped },
	)

	// The player goes away.
	_ = f.conn.Close()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if d, ok := reg.Get(info.ID); ok && !d.Online {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("player still online after disconnecting")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// The volume is kept for the player, and restored when it connects again.
	if v, ok := reg.SavedVolume(info.ID); !ok || v != 50 {
		t.Errorf("saved volume: %d %v", v, ok)
	}
	again := dialFake(t, srv.Addr(), net.HardwareAddr{0x02, 0, 0, 0, 0, 0x01})
	defer again.conn.Close()
	if got := binary.BigEndian.Uint32(again.expect("audg", 0).data[10:14]); got != uint32(volumeGain(50)*65536+0.5) {
		t.Errorf("restored gain: %d", got)
	}
}

// Stopping the server closes player connections, rather than waiting for players
// that keep answering status requests.
func TestShutdownWithPlayer(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	srv := New(Options{Log: zerolog.Nop(), ListenAddr: "127.0.0.1:0"})
	done := make(chan error, 1)
	go func() { done <- srv.Run(ctx) }()
	for srv.Addr() == nil {
		time.Sleep(10 * time.Millisecond)
	}
	f := dialFake(t, srv.Addr(), net.HardwareAddr{0x02, 0, 0, 0, 0, 0x02})
	defer f.conn.Close()
	f.expect("audg", 0)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the server did not stop while a player was connected")
	}
}

// Without an exact seek, the byte offset is estimated from the file size for
// formats whose decoders find the next frame from anywhere; the others start again
// from the beginning, since their bytes past the header do not decode.
func TestEstimatedSeek(t *testing.T) {
	p := &Player{log: zerolog.Nop()}
	for _, c := range []struct {
		mime  string
		at    time.Duration
		bytes string
	}{
		{"audio/flac", 10 * time.Second, "Range: bytes=1000-"},
		{"audio/mpeg", 10 * time.Second, "Range: bytes=1000-"},
		{"audio/ogg", 0, ""},
		{"audio/wav", 0, ""},
		{"audio/aiff", 0, ""},
	} {
		item := playback.StreamItem{
			URL: "http://192.168.1.10:8080/stream/1", MIME: c.mime, Duration: 60 * time.Second,
			Meta: playback.TrackMeta{Size: 6000},
		}
		f, at, err := p.startFrame(item, 10*time.Second, true)
		req := string(f[24:])
		if err != nil || at != c.at || string(f[3:7]) != "????" ||
			(c.bytes == "" && strings.Contains(req, "Range")) || !strings.Contains(req, c.bytes) {
			t.Errorf("%s: %q %v %v", c.mime, f, at, err)
		}
	}
}

// A WAV or AIFF seek starts the stream at the exact sample frame and describes the
// samples in the strm fields, since the stream starts past the header.
func TestPCMSeek(t *testing.T) {
	pcm := PCMFormat{Bits: 24, Rate: 48000, Channels: 2}
	p := &Player{log: zerolog.Nop(), seek: func(context.Context, int64, time.Duration) (SeekPoint, error) {
		return SeekPoint{Offset: 2880104, At: 10 * time.Second, PCM: &pcm}, nil
	}}
	item := playback.StreamItem{
		URL: "http://192.168.1.10:8080/stream/1", MIME: "audio/wav", Duration: 60 * time.Second,
		Meta: playback.TrackMeta{Size: 6000},
	}
	f, at, err := p.startFrame(item, 10*time.Second, true)
	if err != nil || at != 10*time.Second || string(f[2:7]) != "p2421" ||
		!strings.Contains(string(f[24:]), "Range: bytes=2880104-") {
		t.Errorf("wav: %q %v %v", f, at, err)
	}
	// AIFF is big-endian; mono 16-bit at 44.1 kHz.
	pcm = PCMFormat{Bits: 16, Rate: 44100, Channels: 1, BigEndian: true}
	if f, _, err := p.startFrame(item, 10*time.Second, true); err != nil || string(f[3:7]) != "1310" {
		t.Errorf("aiff: %q %v", f, err)
	}
	// A format the strm fields cannot describe starts from the beginning.
	pcm = PCMFormat{Bits: 16, Rate: 44100, Channels: 6}
	if f, at, err := p.startFrame(
		item,
		10*time.Second,
		true,
	); err != nil || at != 0 ||
		strings.Contains(string(f[24:]), "Range") {
		t.Errorf("6 channels: %q %v %v", f, at, err)
	}
	for rate, code := range map[int]byte{8000: '5', 88200: ':', 96000: '9', 176400: ';', 192000: '<', 352800: '=', 384000: '>'} {
		if b, err := (PCMFormat{Bits: 32, Rate: rate, Channels: 2}).fields(); err != nil ||
			b != [4]byte{'3', code, '2', '1'} {
			t.Errorf("%d Hz: %q %v", rate, b, err)
		}
	}
	if _, err := (PCMFormat{Bits: 16, Rate: 705600, Channels: 2}).fields(); err == nil {
		t.Error("705.6 kHz encoded")
	}
}

// statFull is a STAT with buffered output, as from a player that is playing.
func statFull(event string, elapsedMS uint32) []byte {
	b := stat(event, elapsedMS)
	binary.BigEndian.PutUint32(b[7:11], 2<<20)
	binary.BigEndian.PutUint32(b[29:33], 7056000)
	binary.BigEndian.PutUint32(b[33:37], 3000000)
	return b
}

// A player still playing when it connects (after a Brassy restart) is reported as
// playing once its elapsed time moves, and as paused when it stands still.
func TestPlayingBeforeConnecting(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	reg := playback.NewRegistry(db, nil, zerolog.Nop())
	online := make(chan playback.Player, 2)
	reg.OnChange(func(_ string, p playback.Player) {
		if p != nil {
			online <- p
		}
	})
	srv := New(Options{Log: zerolog.Nop(), Registry: reg, ListenAddr: "127.0.0.1:0"})
	go func() { _ = srv.Run(ctx) }()
	for srv.Addr() == nil {
		time.Sleep(10 * time.Millisecond)
	}
	for i, wantState := range []playback.State{playback.StatePlaying, playback.StatePaused} {
		f := dialFake(t, srv.Addr(), net.HardwareAddr{0x02, 0, 0, 0, 1, byte(i)})
		p := <-online
		f.send("STAT", statFull("STMt", 30000))
		second := uint32(31000)
		if wantState == playback.StatePaused {
			second = 30000
		}
		f.send("STAT", statFull("STMt", second))
		st := waitStatus(
			t,
			p.Status(),
			string(wantState),
			func(s playback.PlayerStatus) bool { return s.State == wantState },
		)
		if st.URI != "" || st.Position != time.Duration(second)*time.Millisecond {
			t.Errorf("%s: %+v", wantState, st)
		}
		_ = f.conn.Close()
	}
}

// statOrphan is a STAT from a player playing a stream it got before connecting:
// buffered input (0 once it has decoded all it got) and output.
func statOrphan(elapsedMS uint32, buffered uint32) []byte {
	b := statFull("STMt", elapsedMS)
	binary.BigEndian.PutUint32(b[11:15], buffered)
	return b
}

// statWiiM is a STAT as a WiiM Pro Plus sends it: no buffer sizes, and levels that
// mean nothing.
func statWiiM(elapsedMS uint32) []byte {
	b := stat("STMt", elapsedMS)
	binary.BigEndian.PutUint32(b[11:15], 0xFFFFFFFF)
	binary.BigEndian.PutUint32(b[33:37], 4294696800)
	return b
}

// restartHarness is a server whose single player connected while still playing
// from before a restart, after Brassy sent it stream d.
type restartHarness struct {
	f   *fakePlayer
	p   playback.Player
	reg *playback.Registry
}

func newRestartHarness(t *testing.T, d playback.Delivered, buffered uint32,
	frameAt func(context.Context, int64, int64) (int64, time.Duration, error),
	seek func(context.Context, int64, time.Duration) (SeekPoint, error),
) *restartHarness {
	t.Helper()
	return newRestartHarnessWith(t, d, func(el uint32) []byte { return statOrphan(el, buffered) }, frameAt, seek)
}

// newRestartHarnessWith is newRestartHarness with the player's status reports
// built by stat.
func newRestartHarnessWith(t *testing.T, d playback.Delivered, stat func(elapsedMS uint32) []byte,
	frameAt func(context.Context, int64, int64) (int64, time.Duration, error),
	seek func(context.Context, int64, time.Duration) (SeekPoint, error),
) *restartHarness {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	reg := playback.NewRegistry(db, nil, zerolog.Nop())
	online := make(chan playback.Player, 1)
	reg.OnChange(func(_ string, p playback.Player) {
		if p != nil {
			online <- p
		}
	})
	srv := New(Options{Log: zerolog.Nop(), Registry: reg, ListenAddr: "127.0.0.1:0", FrameAt: frameAt, Seek: seek})
	go func() { _ = srv.Run(ctx) }()
	for srv.Addr() == nil {
		time.Sleep(10 * time.Millisecond)
	}
	f := dialFake(t, srv.Addr(), net.HardwareAddr{0x02, 0, 0, 0, 2, 1})
	t.Cleanup(func() { f.conn.Close() })
	f.expect("audg", 0)
	p := <-online
	// The stream handler recorded how far the last stream to this address got.
	if err := reg.SaveDelivered(ctx, "127.0.0.1", "slimproto", d); err != nil {
		t.Fatal(err)
	}
	f.send("STAT", stat(30000))
	f.send("STAT", stat(31000))
	waitStatus(
		t,
		p.Status(),
		"orphan playing",
		func(s playback.PlayerStatus) bool { return s.State == playback.StatePlaying },
	)
	return &restartHarness{f: f, p: p, reg: reg}
}

var restartItem = playback.StreamItem{
	TrackID: 7, URL: "http://192.168.1.10:8080/stream/7?s=t&n=1", MIME: "audio/flac",
	Duration: 4 * time.Minute, Meta: playback.TrackMeta{Size: 24000}, StartAt: 31 * time.Second,
}

// A stream cut by the restart continues without a gap: the rest of the track, from
// the frame the cut came in, follows as the next stream.
func TestContinueCutStream(t *testing.T) {
	ctx := context.Background()
	h := newRestartHarness(t, playback.Delivered{TrackID: 7, End: 5100}, 2000,
		func(_ context.Context, id int64, off int64) (int64, time.Duration, error) {
			if id != 7 || off != 5100 {
				return 0, 0, errors.New("unexpected lookup")
			}
			return 5000, 40 * time.Second, nil
		}, nil)
	if err := h.p.Load(ctx, restartItem, true); err != nil {
		t.Fatal(err)
	}
	// Nothing is stopped or restarted while the buffered audio plays.
	select {
	case fr := <-h.f.frames:
		t.Fatalf("sent %s %q before the cut stream was decoded", fr.op, fr.data)
	case <-time.After(100 * time.Millisecond):
	}
	waitStatus(t, h.p.Status(), "playing the current entry", func(s playback.PlayerStatus) bool {
		return s.State == playback.StatePlaying && s.URI == restartItem.URL && s.Position == 31*time.Second
	})
	h.f.event("STMd", 35000)
	if got := string(h.f.expect("strm", cmdStart).data[24:]); !strings.Contains(got, "Range: bytes=5000-") {
		t.Errorf("continuation: %q", got)
	}
	h.f.event("STMs", 0)
	h.f.event("STMt", 2000)
	waitStatus(t, h.p.Status(), "position in the continuation", func(s playback.PlayerStatus) bool {
		return s.URI == restartItem.URL && s.Position == 42*time.Second
	})
}

// A WiiM goes silent when its stream is cut, but reports playing on with an elapsed
// time that counts the silence, and no buffer levels. Its playback is reported at
// position 0, so the session uses its saved position, and the track is started
// again there at once instead of being continued.
func TestRestartOnAWiiM(t *testing.T) {
	ctx := context.Background()
	h := newRestartHarnessWith(t, playback.Delivered{TrackID: 7, End: 5100}, statWiiM,
		func(context.Context, int64, int64) (int64, time.Duration, error) { return 5000, 40 * time.Second, nil }, nil)
	h.f.send("STAT", statWiiM(32000))
	waitStatus(t, h.p.Status(), "orphan at position 0", func(s playback.PlayerStatus) bool {
		return s.State == playback.StatePlaying && s.Position == 0
	})
	if err := h.p.Load(ctx, restartItem, true); err != nil {
		t.Fatal(err)
	}
	h.f.expect("strm", cmdStop)
	if got := string(h.f.expect("strm", cmdStart).data[24:]); strings.Contains(got, "Range: bytes=5000-") {
		t.Errorf("continued the cut stream: %q", got)
	}
}

// A track sent whole before the restart is taken over as it plays, and the next
// track follows gaplessly; its decoder is done (the stream buffer is drained).
func TestTakeOverCompleteStream(t *testing.T) {
	ctx := context.Background()
	h := newRestartHarness(t, playback.Delivered{TrackID: 7, End: 24000, Complete: true}, 0, nil, nil)
	if err := h.p.Load(ctx, restartItem, true); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, h.p.Status(), "playing", func(s playback.PlayerStatus) bool {
		return s.State == playback.StatePlaying && s.URI == restartItem.URL
	})
	next := playback.StreamItem{TrackID: 8, URL: "http://192.168.1.10:8080/stream/8?s=t&n=2", MIME: "audio/flac"}
	if err := h.p.SetNext(ctx, &next); err != nil {
		t.Fatal(err)
	}
	if got := string(h.f.expect("strm", cmdStart).data[24:]); !strings.HasPrefix(got, "GET /stream/8?") {
		t.Errorf("next track: %q", got)
	}
}

// A WAV or AIFF stream stops where the sound data ends, before any tags: one that
// got there before the restart is taken over as sent whole.
func TestTakeOverCompletePCMStream(t *testing.T) {
	ctx := context.Background()
	h := newRestartHarness(t, playback.Delivered{TrackID: 7, End: 23000}, 0, nil,
		func(_ context.Context, id int64, pos time.Duration) (SeekPoint, error) {
			return SeekPoint{
				Offset:   44,
				End:      23000,
				AudioEnd: 23000,
				PCM:      &PCMFormat{Bits: 16, Rate: 44100, Channels: 2},
			}, nil
		})
	item := restartItem
	item.MIME = "audio/aiff"
	if err := h.p.Load(ctx, item, true); err != nil {
		t.Fatal(err)
	}
	select {
	case fr := <-h.f.frames:
		t.Fatalf("sent %s %q instead of taking the stream over", fr.op, fr.data)
	case <-time.After(100 * time.Millisecond):
	}
	waitStatus(t, h.p.Status(), "playing", func(s playback.PlayerStatus) bool {
		return s.State == playback.StatePlaying && s.URI == item.URL
	})
}

// A seeked M4A stream with a rebuilt head stops at the end of its mdat, before
// anything stored after it: one that got there is taken over as sent whole, though
// the track's start point is the file as it is.
func TestTakeOverCompleteM4AStream(t *testing.T) {
	ctx := context.Background()
	h := newRestartHarness(t, playback.Delivered{TrackID: 7, End: 23000}, 0, nil,
		func(_ context.Context, _ int64, pos time.Duration) (SeekPoint, error) {
			if pos != 0 {
				return SeekPoint{}, errors.New("unexpected seek")
			}
			return SeekPoint{AudioEnd: 23000}, nil
		})
	item := restartItem
	item.MIME, item.Codec = "audio/mp4", "aac"
	if err := h.p.Load(ctx, item, true); err != nil {
		t.Fatal(err)
	}
	select {
	case fr := <-h.f.frames:
		t.Fatalf("sent %s %q instead of taking the stream over", fr.op, fr.data)
	case <-time.After(100 * time.Millisecond):
	}
	waitStatus(t, h.p.Status(), "playing", func(s playback.PlayerStatus) bool {
		return s.State == playback.StatePlaying && s.URI == item.URL
	})
}

// When the last stream was for another track (the next one was already being
// fetched), the current entry is started again.
func TestRestartWhenTheLastStreamWasAnother(t *testing.T) {
	h := newRestartHarness(t, playback.Delivered{TrackID: 8, End: 100}, 2000, nil, nil)
	if err := h.p.Load(context.Background(), restartItem, true); err != nil {
		t.Fatal(err)
	}
	h.f.expect("strm", cmdStop)
	h.f.expect("strm", cmdStart)
}

// An Ogg Vorbis seek asks for the header pages followed by the page at the
// position, through the stream URL rather than a Range.
func TestOggSeek(t *testing.T) {
	p := &Player{log: zerolog.Nop(), seek: func(context.Context, int64, time.Duration) (SeekPoint, error) {
		return SeekPoint{At: 59809 * time.Millisecond, Query: url.Values{"head": {"3974"}, "from": {"1300321"}}}, nil
	}}
	item := playback.StreamItem{
		URL: "http://192.168.1.10:8080/stream/1?s=tok&n=2", MIME: "audio/ogg",
		Duration: 60 * time.Second, Meta: playback.TrackMeta{Size: 16201399},
	}
	f, at, err := p.startFrame(item, time.Minute, true)
	if err != nil || at != 59809*time.Millisecond || f[2] != 'o' || string(f[3:7]) != "????" ||
		string(f[24:]) != "GET /stream/1?from=1300321&head=3974&n=2&s=tok HTTP/1.0\r\n\r\n" {
		t.Errorf("ogg: %q %v %v", f, at, err)
	}
}

// A WAV or AIFF track starts past its header with its format in the strm fields,
// from the start too, and stops where the sound data ends, before any tags.
func TestPCMStart(t *testing.T) {
	var asked []time.Duration
	seekErr := error(nil)
	p := &Player{log: zerolog.Nop(), seek: func(_ context.Context, _ int64, pos time.Duration) (SeekPoint, error) {
		asked = append(asked, pos)
		return SeekPoint{
			Offset: 72 + 16,
			End:    225177428,
			At:     0,
			PCM:    &PCMFormat{Bits: 24, Rate: 48000, Channels: 2, BigEndian: true},
		}, seekErr
	}}
	item := playback.StreamItem{URL: "http://192.168.1.10:8080/stream/1", MIME: "audio/aiff", Duration: time.Minute}
	f, at, err := p.startFrame(item, 0, true)
	if err != nil || at != 0 || string(f[2:7]) != "p2420" ||
		string(
			f[24:],
		) != "GET /stream/1 HTTP/1.0\r\nRange: bytes=88-225177427\r\n\r\n" || len(asked) != 1 || asked[0] != 0 {
		t.Errorf("aiff from the start: %q %v %v %v", f, at, err, asked)
	}
	// Other formats need no lookup to start from the beginning.
	asked = nil
	item.MIME = "audio/flac"
	if f, _, err := p.startFrame(
		item,
		0,
		true,
	); err != nil || len(asked) != 0 ||
		strings.Contains(string(f[24:]), "Range") {
		t.Errorf("flac from the start: %q %v %v", f, err, asked)
	}
	// A file the lookup can't describe plays whole, its format left to the stream.
	seekErr = errors.New("float samples")
	item.MIME = "audio/wav"
	if f, _, err := p.startFrame(
		item,
		0,
		true,
	); err != nil || string(f[3:7]) != "????" ||
		strings.Contains(string(f[24:]), "Range") {
		t.Errorf("unsupported wav: %q %v", f, err)
	}
}

// M4A files are sent as AAC in an MP4 container ('a' with '5') or as ALAC ('l'),
// only to players that announce the codec, and a seek in them starts the track
// again, since their frames are found through the index at the start of the file.
func TestM4A(t *testing.T) {
	wiim := &Hello{Codecs: []string{"alc", "aac", "ogg", "flc", "aif", "pcm", "mp3"}}
	p := &Player{log: zerolog.Nop(), hello: wiim}
	item := playback.StreamItem{
		URL: "http://192.168.1.10:8080/stream/1", MIME: "audio/mp4", Codec: "aac",
		Duration: time.Minute, Meta: playback.TrackMeta{Size: 6000},
	}
	f, at, err := p.startFrame(item, 0, true)
	if err != nil || at != 0 || string(f[2:7]) != "a5???" || strings.Contains(string(f[24:]), "Range") {
		t.Errorf("aac: %q %v %v", f, at, err)
	}
	item.Codec = "alac"
	if f, _, err := p.startFrame(item, 0, true); err != nil || string(f[2:7]) != "l????" {
		t.Errorf("alac: %q %v", f, err)
	}
	if f, at, err := p.startFrame(
		item,
		10*time.Second,
		true,
	); err != nil || at != 0 ||
		strings.Contains(string(f[24:]), "Range") {
		t.Errorf("alac seek: %q %v %v", f, at, err)
	}
	item.Codec = "aac"
	if f, at, err := p.startFrame(
		item,
		10*time.Second,
		true,
	); err != nil || at != 0 ||
		strings.Contains(string(f[24:]), "Range") {
		t.Errorf("aac seek: %q %v %v", f, at, err)
	}
	// An ADTS stream still seeks by an estimated offset.
	adts := item
	adts.MIME, adts.Codec = "audio/aac", "aac"
	if f, at, err := p.startFrame(adts, 10*time.Second, true); err != nil || at != 10*time.Second ||
		string(f[2:7]) != "a????" || !strings.Contains(string(f[24:]), "Range: bytes=1000-") {
		t.Errorf("adts seek: %q %v %v", f, at, err)
	}
	// A player that doesn't announce the codec is not sent the file.
	p.hello = &Hello{Codecs: []string{"flc", "pcm", "aif", "mp3", "ogg"}}
	for _, c := range []string{"aac", "alac"} {
		item.Codec = c
		if _, _, err := p.startFrame(item, 0, true); err == nil {
			t.Errorf("%s sent to a player without it", c)
		}
	}
	item.Codec = "mp4a.unknown"
	p.hello = wiim
	if _, _, err := p.startFrame(item, 0, true); err == nil {
		t.Error("unknown MP4 codec sent")
	}
	if got := wiim.Formats(); !slices.Contains(got, "audio/mp4") {
		t.Errorf("formats: %v", got)
	}
}

// An M4A seek asks the stream handler for a head rebuilt to start at the sample,
// followed by the audio from there, through the stream URL rather than a Range.
func TestM4ASeek(t *testing.T) {
	p := &Player{
		log: zerolog.Nop(), hello: &Hello{Codecs: []string{"aac", "alc"}},
		seek: func(context.Context, int64, time.Duration) (SeekPoint, error) {
			return SeekPoint{At: 59989 * time.Millisecond, Query: url.Values{"mp4sample": {"2812"}}}, nil
		},
	}
	item := playback.StreamItem{
		URL: "http://192.168.1.10:8080/stream/1?s=tok&n=2", MIME: "audio/mp4", Codec: "aac",
		Duration: time.Minute, Meta: playback.TrackMeta{Size: 6000},
	}
	f, at, err := p.startFrame(item, time.Minute, true)
	if err != nil || at != 59989*time.Millisecond || string(f[2:7]) != "a5???" ||
		string(f[24:]) != "GET /stream/1?mp4sample=2812&n=2&s=tok HTTP/1.0\r\n\r\n" {
		t.Errorf("m4a seek: %q %v %v", f, at, err)
	}
}

// A start is resent only once startRetry has passed since it was last sent, not
// at whichever retry tick comes first: a seek sent just before a tick would
// otherwise reach the player twice.
func TestRetryStartWaits(t *testing.T) {
	conn, peer := net.Pipe()
	defer conn.Close()
	defer peer.Close()
	sent := make(chan struct{}, 4)
	go func() {
		buf := make([]byte, 256)
		for {
			if _, err := peer.Read(buf); err != nil {
				return
			}
			sent <- struct{}{}
		}
	}()
	p := &Player{conn: conn, log: zerolog.Nop(), pending: []byte("start"), attempts: 1, sentAt: time.Now()}
	p.retryStart()
	if p.attempts != 1 {
		t.Fatalf("resent %v after sending: attempts %d", time.Since(p.sentAt), p.attempts)
	}
	p.sentAt = time.Now().Add(-startRetry)
	p.retryStart()
	if p.attempts != 2 || time.Since(p.sentAt) >= startRetry {
		t.Fatalf("not resent after startRetry: attempts %d", p.attempts)
	}
	select {
	case <-sent:
	case <-time.After(time.Second):
		t.Fatal("no frame written")
	}
	p.retryStart()
	if p.attempts != 2 {
		t.Errorf("resent again at once: attempts %d", p.attempts)
	}
}

// The log of a start shows what it asks for, without the session token.
func TestSentRequest(t *testing.T) {
	for _, c := range []struct{ req, path, rng string }{
		{httpRequest("/stream/7?s=secret&n=3", 0, 0), "/stream/7?n=3", ""},
		{httpRequest("/stream/7?s=secret&n=3&mp4sample=50", 1000, 0), "/stream/7?mp4sample=50&n=3", "bytes=1000-"},
		{httpRequest("/stream/7?s=secret&n=3", 10, 20), "/stream/7?n=3", "bytes=10-19"},
		{"", "", ""},
	} {
		path, rng := sentRequest(c.req)
		if path != c.path || rng != c.rng {
			t.Errorf("%q: %q %q, want %q %q", c.req, path, rng, c.path, c.rng)
		}
		if strings.Contains(path, "secret") {
			t.Errorf("token logged: %q", path)
		}
	}
}

// A WiiM's Squeezelite client reports our stream as playing after another input took
// the WiiM. Once its input mode says so, past the grace after a start, the player
// reports itself stopped and detached; a start of ours makes it ours again.
func TestOtherInputDetaches(t *testing.T) {
	conn, peer := net.Pipe()
	defer conn.Close()
	defer peer.Close()
	go func() { _, _ = io.Copy(io.Discard, peer) }()
	var reads int
	input := "Spotify Connect"
	p := &Player{
		conn: conn, log: zerolog.Nop(), volume: 100, status: make(chan playback.PlayerStatus, 8),
		hello: &Hello{Codecs: []string{"flc"}},
		otherInput: func(context.Context) (string, error) {
			reads++
			return input, nil
		},
	}
	item := playback.StreamItem{
		URL: "http://192.168.1.10:8080/stream/1?s=tok", MIME: "audio/flac", Codec: "flac",
		Duration: time.Minute,
	}
	if err := p.start(item, 0, true); err != nil {
		t.Fatal(err)
	}
	p.mu.Lock()
	p.pending, p.started = nil, true
	p.mu.Unlock()
	drain := func() {
		for len(p.status) > 0 {
			<-p.status
		}
	}
	drain()

	p.checkInput()
	if reads != 0 {
		t.Fatal("input read within the grace after a start")
	}

	p.mu.Lock()
	p.sentAt = time.Now().Add(-inputGrace)
	p.mu.Unlock()
	p.checkInput()
	st := <-p.status
	if !st.Detached || st.State != playback.StateStopped || st.URI != "" {
		t.Fatalf("other input: %+v", st)
	}
	p.checkInput()
	if len(p.status) != 0 {
		t.Error("the same reading reported again")
	}

	input = ""
	p.checkInput()
	if st := <-p.status; st.Detached || st.State != playback.StatePlaying || st.URI != item.URL {
		t.Fatalf("back to ours: %+v", st)
	}

	// A start of ours clears the reading at once, before the WiiM's mode catches up.
	input = "Spotify Connect"
	p.mu.Lock()
	p.otherSource = input
	p.mu.Unlock()
	if err := p.start(item, 0, true); err != nil {
		t.Fatal(err)
	}
	if st := <-p.status; st.Detached || st.State != playback.StateLoading {
		t.Fatalf("after a start: %+v", st)
	}
}

// A next track set while another input owns the player waits: sending it would take
// the player back, even before the session has seen the player detach.
func TestSetNextWaitsWhileAnotherInputOwns(t *testing.T) {
	conn, peer := net.Pipe()
	defer conn.Close()
	defer peer.Close()
	sent := make(chan struct{}, 4)
	go func() {
		buf := make([]byte, 256)
		for {
			if _, err := peer.Read(buf); err != nil {
				return
			}
			sent <- struct{}{}
		}
	}()
	p := &Player{
		conn: conn, log: zerolog.Nop(), volume: 100, status: make(chan playback.PlayerStatus, 8),
		hello: &Hello{Codecs: []string{"flc"}}, cur: &track{}, started: true, decoded: true,
		otherSource: "Spotify Connect",
	}
	item := playback.StreamItem{
		URL: "http://192.168.1.10:8080/stream/2?s=tok", MIME: "audio/flac", Codec: "flac",
		Duration: time.Minute,
	}
	if err := p.SetNext(context.Background(), &item); err != nil {
		t.Fatal(err)
	}
	select {
	case <-sent:
		t.Fatal("next track sent while another input owns the player")
	case <-time.After(100 * time.Millisecond):
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.nextSent != nil || p.next == nil {
		t.Errorf("next track not kept waiting: sent %v, next %v", p.nextSent, p.next)
	}
}

// A reading taken while a new stream was sent describes the old one, and is dropped.
func TestOtherInputReadAcrossAStart(t *testing.T) {
	p := &Player{
		log: zerolog.Nop(), status: make(chan playback.PlayerStatus, 8),
		cur: &track{}, started: true, sentAt: time.Now().Add(-inputGrace),
	}
	p.otherInput = func(context.Context) (string, error) {
		p.mu.Lock()
		p.sentAt = time.Now()
		p.mu.Unlock()
		return "Spotify Connect", nil
	}
	p.checkInput()
	if p.otherSource != "" || len(p.status) != 0 {
		t.Errorf("stale reading kept: %q", p.otherSource)
	}
}

// A WiiM that connects reporting playback left over from before is reported playing
// only once its input is known not to be another one: its Squeezelite client does the
// same when it reconnects while Spotify Connect plays on the WiiM.
func TestLeftoverPlaybackWaitsForTheInput(t *testing.T) {
	for _, input := range []string{"", "Spotify Connect"} {
		t.Run("input="+input, func(t *testing.T) {
			read := make(chan struct{}, 4)
			p := &Player{
				log: zerolog.Nop(), volume: 100, status: make(chan playback.PlayerStatus, 16),
				otherInput: func(context.Context) (string, error) {
					read <- struct{}{}
					return input, nil
				},
			}
			// The WiiM's leftover reports: no buffer levels, an elapsed time that moves.
			leftover := func(el uint32) {
				p.handleStat(&Stat{Event: "STMt", OutputFullness: 1, BufferFullness: 0xFFFFFFFF, ElapsedMS: el})
			}
			leftover(1000)
			leftover(2000)
			select {
			case <-read:
			case <-time.After(time.Second):
				t.Fatal("the input was not read")
			}
			for _, st := range drainStatus(p) {
				if st.State == playback.StatePlaying {
					t.Fatalf("reported playing before the input was known: %+v", st)
				}
			}
			waitFor := func(what string, ok func(playback.PlayerStatus) bool) {
				t.Helper()
				deadline := time.Now().Add(time.Second)
				for time.Now().Before(deadline) {
					leftover(3000)
					if slices.ContainsFunc(drainStatus(p), ok) {
						return
					}
					time.Sleep(10 * time.Millisecond)
				}
				t.Fatalf("no status: %s", what)
			}
			if input == "" {
				waitFor("playing", func(st playback.PlayerStatus) bool { return st.State == playback.StatePlaying })
			} else {
				waitFor("detached", func(st playback.PlayerStatus) bool { return st.Detached })
			}
		})
	}
}

// A failed reading of a leftover player's input, started by a report or by the
// watchInput ticker, is retried every inputEvery, not on each of the reports that come
// about once a second.
func TestLeftoverInputReadBacksOff(t *testing.T) {
	read := make(chan struct{}, 16)
	p := &Player{
		log: zerolog.Nop(), volume: 100, status: make(chan playback.PlayerStatus, 16),
		otherInput: func(context.Context) (string, error) {
			read <- struct{}{}
			return "", errors.New("unreachable")
		},
	}
	leftover := func(el uint32) {
		p.handleStat(&Stat{Event: "STMt", OutputFullness: 1, BufferFullness: 0xFFFFFFFF, ElapsedMS: el})
	}
	waitRead := func() {
		t.Helper()
		select {
		case <-read:
		case <-time.After(time.Second):
			t.Fatal("the input was not read")
		}
	}
	leftover(1000)
	leftover(2000)
	waitRead()
	// idle lets a failed reading finish, so inputBusy does not hold back a new one.
	idle := func() {
		deadline := time.Now().Add(time.Second)
		for {
			p.mu.Lock()
			busy := p.inputBusy
			p.mu.Unlock()
			if !busy || time.Now().After(deadline) {
				return
			}
			time.Sleep(time.Millisecond)
		}
	}
	reports := func(from uint32) {
		t.Helper()
		for el := from; el < from+5000; el += 1000 {
			idle()
			leftover(el)
		}
		select {
		case <-read:
			t.Fatal("a failed reading retried on the next report")
		case <-time.After(100 * time.Millisecond):
		}
	}
	reports(3000)
	p.mu.Lock()
	p.inputTried = time.Now().Add(-inputEvery)
	p.mu.Unlock()
	leftover(8000)
	waitRead()

	// A reading of the ticker's counts too.
	idle()
	p.mu.Lock()
	p.inputTried = time.Now().Add(-inputEvery)
	p.mu.Unlock()
	p.checkInput()
	waitRead()
	reports(9000)
}

func drainStatus(p *Player) []playback.PlayerStatus {
	var out []playback.PlayerStatus
	for len(p.status) > 0 {
		out = append(out, <-p.status)
	}
	return out
}

// fullPlayer is a player near the end of its last track, whose session is too busy
// to take any more statuses.
func fullPlayer(t *testing.T) *Player {
	t.Helper()
	p := &Player{
		log: zerolog.Nop(), status: make(chan playback.PlayerStatus, 4), started: true,
		cur: &track{item: playback.StreamItem{URL: "http://192.168.1.10:8080/stream/1", Duration: time.Minute}},
	}
	for range cap(p.status) {
		p.handleStat(&Stat{Event: "STMt", ElapsedMS: 59000})
	}
	return p
}

func TestEndSurvivesBusySession(t *testing.T) {
	p := fullPlayer(t)
	p.handleStat(&Stat{Event: "STMu"})
	for _, st := range drainStatus(p) {
		if st.Ended {
			t.Fatalf("ended before the end: %+v", st)
		}
	}
	p.handleStat(&Stat{Event: "STMt"})
	p.handleStat(&Stat{Event: "STMt"})
	got := drainStatus(p)
	if len(got) != 2 || !got[0].Ended || got[0].State != playback.StateStopped || got[1].Ended {
		t.Errorf("the end must arrive once: %+v", got)
	}
}

// A stop asked for before the session heard of the end wins over it.
func TestStopDropsUnreportedEnd(t *testing.T) {
	p := fullPlayer(t)
	server, client := net.Pipe()
	defer server.Close()
	go func() { _, _ = io.Copy(io.Discard, client) }()
	p.conn = server
	p.handleStat(&Stat{Event: "STMu"})
	drainStatus(p)
	if err := p.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := drainStatus(p); len(got) != 1 || got[0].Ended {
		t.Errorf("after stop: %+v", got)
	}
}
