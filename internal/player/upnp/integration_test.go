package upnp_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/brassy/brassy/internal/events"
	"github.com/brassy/brassy/internal/library"
	"github.com/brassy/brassy/internal/playback"
	"github.com/brassy/brassy/internal/player/upnp"
	"github.com/brassy/brassy/internal/player/upnp/upnptest"
	"github.com/brassy/brassy/internal/store"
)

type rig struct {
	drv    *upnp.Driver
	fake   *upnptest.Renderer
	svc    *playback.Service
	reg    *playback.Registry
	server *httptest.Server
}

func newRig(t *testing.T, o upnptest.Options) *rig {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		if _, err := db.W.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO library_root(id, path, name) VALUES (1, '/music', 'music')`)
	exec(`INSERT INTO artwork(id, hash, source, mime) VALUES (1, 'abc', 'folder', 'image/jpeg')`)
	exec(`INSERT INTO album(id, title, sort_title, album_artist, group_key, artwork_id, added_at, updated_at)
		VALUES (1, 'Live & Loud', 'Live & Loud', 'The Band', 'k', 1, 0, 0)`)
	for i := 1; i <= 3; i++ {
		exec(`INSERT INTO track(id, root_id, path, rel_dir, size, mtime, album_id, title, artist, track_no, duration_ms,
			codec, container, mime, sample_rate, bit_depth, channels, lossless, added_at, updated_at)
			VALUES (?, 1, ?, '', 1000, 0, 1, ?, 'The Band', ?, 240000, 'flac', 'flac', 'audio/flac', 96000, 24, 2, 1, 0, 0)`,
			i, fmt.Sprintf("/music/%d.flac", i), fmt.Sprintf("Part <%d>", i), i)
	}

	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	bus := events.New()
	reg := playback.NewRegistry(db, bus, zerolog.Nop())
	svc := playback.NewService(ctx, db, library.New(db), reg, bus, testLog(t), func(playback.PlayerInfo) string {
		return server.URL
	})
	drv := upnp.NewDriver(upnp.Options{
		Log: zerolog.Nop(), Registry: reg, Mux: mux, DisableListen: true,
		CallbackBase: func(netip.Addr) string { return server.URL },
	})
	fake := upnptest.New(o)
	t.Cleanup(func() {
		cancel()
		svc.Wait()
		fake.Close()
		server.Close()
		db.Close()
	})
	if err := drv.Add(ctx, fake.Location()); err != nil {
		t.Fatal(err)
	}
	return &rig{drv: drv, fake: fake, svc: svc, reg: reg, server: server}
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestGaplessPlaybackOnRenderer(t *testing.T) {
	r := newRig(t, upnptest.Options{Name: "Living Room", Manufacturer: "Linkplay", Model: "WiiM Pro"})
	ctx := context.Background()
	dev, ok := r.reg.Get(r.fake.UDN)
	if !ok || !dev.Online || dev.Name != "Living Room" || !dev.Capabilities.Gapless {
		t.Fatalf("device = %+v", dev)
	}
	if len(dev.Capabilities.Formats) != 3 {
		t.Errorf("formats from GetProtocolInfo: %v", dev.Capabilities.Formats)
	}
	eventually(t, "GENA subscriptions", func() bool { return r.fake.Subscribed("avt") && r.fake.Subscribed("rc") })

	s, err := r.svc.Session(r.fake.UDN)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Enqueue(ctx, []int64{1, 2, 3}, playback.ModeReplace, true, 0); err != nil {
		t.Fatal(err)
	}
	eventually(t, "playing", func() bool { return s.Snapshot().State == playback.StatePlaying })
	state, uri, _, _ := r.fake.State()
	if state != "PLAYING" || !strings.Contains(uri, "/stream/1?") || !strings.HasPrefix(uri, r.server.URL) {
		t.Fatalf("renderer: %s %s", state, uri)
	}
	meta := r.fake.Metadata()
	for _, want := range []string{
		"<dc:title>Part &lt;1&gt;</dc:title>", "<upnp:album>Live &amp; Loud</upnp:album>",
		"/art/1?size=600", `protocolInfo="http-get:*:audio/flac:DLNA.ORG_OP=01`, `sampleFrequency="96000"`,
		`duration="0:04:00.000"`, "object.item.audioItem.musicTrack",
	} {
		if !strings.Contains(meta, want) {
			t.Errorf("DIDL-Lite is missing %q:\n%s", want, meta)
		}
	}

	// The next track is preloaded, and the handoff advances the session.
	eventually(
		t,
		"SetNextAVTransportURI",
		func() bool { _, _, next, _ := r.fake.State(); return strings.Contains(next, "/stream/2?") },
	)
	r.fake.FinishTrack()
	eventually(t, "gapless advance", func() bool { return s.Snapshot().Index == 1 })
	eventually(
		t,
		"preload of track 3",
		func() bool { _, _, next, _ := r.fake.State(); return strings.Contains(next, "/stream/3?") },
	)
	if n := count(r.fake.Actions(), "SetAVTransportURI"); n != 1 {
		t.Errorf("SetAVTransportURI called %d times; a gapless advance must not reload", n)
	}

	// Last track: no next URI is left, so the renderer stops and so does the session.
	r.fake.FinishTrack()
	eventually(t, "advance to 3", func() bool { return s.Snapshot().Index == 2 })
	r.fake.FinishTrack()
	eventually(t, "stopped at the end", func() bool { return s.Snapshot().State == playback.StateStopped })

	// Volume both ways.
	if err := s.SetVolume(ctx, 42); err != nil {
		t.Fatal(err)
	}
	if _, _, _, v := r.fake.State(); v != 42 {
		t.Errorf("renderer volume = %d", v)
	}
	r.fake.SetVolumeLocally(17)
	eventually(t, "volume from device", func() bool { return s.Snapshot().Volume == 17 })
}

func TestNonGaplessFallbackAndPolling(t *testing.T) {
	r := newRig(t, upnptest.Options{NoGapless: true, NoEvents: true})
	ctx := context.Background()
	s, err := r.svc.Session(r.fake.UDN)
	if err != nil {
		t.Fatal(err)
	}
	if s.Snapshot().Gapless {
		t.Fatal("gapless should be off without SetNextAVTransportURI")
	}
	if err := s.Enqueue(ctx, []int64{1, 2}, playback.ModeReplace, true, 0); err != nil {
		t.Fatal(err)
	}
	// Without GENA the control point polls once per second while playing.
	eventually(t, "playing (polled)", func() bool { return s.Snapshot().State == playback.StatePlaying })
	// FinishTrack jumps to the end; get close to it first, as real playback would.
	if err := s.Seek(ctx, 3*time.Minute+58*time.Second); err != nil {
		t.Fatal(err)
	}
	r.fake.FinishTrack()
	eventually(t, "advance by reloading", func() bool { return s.Snapshot().Index == 1 })
	// The session publishes the new index just before it sends SetAVTransportURI.
	eventually(t, "second SetAVTransportURI", func() bool { return count(r.fake.Actions(), "SetAVTransportURI") == 2 })
	if count(r.fake.Actions(), "SetNextAVTransportURI") != 0 {
		t.Error("SetNextAVTransportURI must not be used")
	}
}

func TestDetachWhenAnotherAppTakesOver(t *testing.T) {
	r := newRig(t, upnptest.Options{})
	ctx := context.Background()
	s, err := r.svc.Session(r.fake.UDN)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Enqueue(ctx, []int64{1, 2}, playback.ModeReplace, true, 0); err != nil {
		t.Fatal(err)
	}
	eventually(t, "playing", func() bool { return s.Snapshot().State == playback.StatePlaying })
	before := len(r.fake.Actions())
	r.fake.TakeOver("x-spotify:track:example")
	eventually(t, "detached", func() bool { return s.Snapshot().Detached })
	time.Sleep(1500 * time.Millisecond) // a few poll cycles
	for _, a := range r.fake.Actions()[before:] {
		switch a {
		case "GetTransportInfo", "GetPositionInfo", "GetVolume", "GetMute":
		default:
			t.Errorf("a detached session sent %s", a)
		}
	}
	// Pressing play again reclaims the renderer.
	if err := s.Play(ctx, nil); err != nil {
		t.Fatal(err)
	}
	eventually(t, "reattached", func() bool {
		_, uri, _, _ := r.fake.State()
		return !s.Snapshot().Detached && strings.Contains(uri, "/stream/1?")
	})
}

func count(list []string, s string) int {
	n := 0
	for _, x := range list {
		if x == s {
			n++
		}
	}
	return n
}

// TestNoFlickerWithSlowRenderer reproduces renderers that keep reporting the old
// state for a while after a command: the session must not flip back and forth.
func TestNoFlickerWithSlowRenderer(t *testing.T) {
	r := newRig(t, upnptest.Options{Lag: 700 * time.Millisecond})
	ctx := context.Background()
	s, err := r.svc.Session(r.fake.UDN)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Enqueue(ctx, []int64{1, 2}, playback.ModeReplace, true, 0); err != nil {
		t.Fatal(err)
	}
	eventually(t, "playing", func() bool { return s.Snapshot().State == playback.StatePlaying })
	time.Sleep(1200 * time.Millisecond) // let the start-up settle

	// watch samples the session for d and fails on any sample for which ok is false.
	watch := func(what string, d time.Duration, ok func(playback.Snapshot) bool) {
		t.Helper()
		end := time.Now().Add(d)
		for time.Now().Before(end) {
			if snap := s.Snapshot(); !ok(snap) {
				t.Fatalf(
					"%s: unexpected state %s, position %d ms, volume %d",
					what,
					snap.State,
					snap.PositionMS,
					snap.Volume,
				)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}

	if err := s.Pause(ctx); err != nil {
		t.Fatal(err)
	}
	watch("after pause", 2*time.Second, func(x playback.Snapshot) bool { return x.State == playback.StatePaused })

	if err := s.Play(ctx, nil); err != nil {
		t.Fatal(err)
	}
	watch("after play", 2*time.Second, func(x playback.Snapshot) bool { return x.State == playback.StatePlaying })

	if err := s.Seek(ctx, 120*time.Second); err != nil {
		t.Fatal(err)
	}
	watch("after seek", 2*time.Second, func(x playback.Snapshot) bool { return x.PositionMS >= 119000 })

	if err := s.SetVolume(ctx, 70); err != nil {
		t.Fatal(err)
	}
	watch("after volume", 2*time.Second, func(x playback.Snapshot) bool { return x.Volume == 70 })
}

// TestTransferKeepsPosition moves playback to a slow renderer and checks that it
// continues at the same position without ever being heard from the start of the
// track: either the renderer accepts Seek before Play, or the session mutes it
// until the seek has happened.
func TestTransferKeepsPosition(t *testing.T) {
	for _, tc := range []struct {
		name            string
		seekWhenStopped bool
	}{{"seek before play", true}, {"muted start", false}} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, upnptest.Options{Lag: 500 * time.Millisecond, SeekWhenStopped: tc.seekWhenStopped})
			ctx := context.Background()
			src := upnptest.New(upnptest.Options{Name: "Source", UDN: "uuid:00000000-0000-0000-0000-0000000000a1"})
			defer src.Close()
			if err := r.drv.Add(ctx, src.Location()); err != nil {
				t.Fatal(err)
			}
			from, err := r.svc.Session(src.UDN)
			if err != nil {
				t.Fatal(err)
			}
			if err := from.Enqueue(ctx, []int64{1, 2}, playback.ModeReplace, true, 0); err != nil {
				t.Fatal(err)
			}
			eventually(t, "source playing", func() bool { return from.Snapshot().State == playback.StatePlaying })
			if err := from.Seek(ctx, 90*time.Second); err != nil {
				t.Fatal(err)
			}

			if err := r.svc.Transfer(ctx, src.UDN, r.fake.UDN); err != nil {
				t.Fatal(err)
			}
			to, _ := r.svc.Session(r.fake.UDN)
			deadline := time.Now().Add(5 * time.Second)
			for {
				if to.Snapshot().Muted {
					t.Fatal("the internal start mute must not be shown to the user")
				}
				state, _, _, _ := r.fake.State()
				if state == "PLAYING" && r.fake.Position() >= 89*time.Second && !r.fake.Muted() {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("target not playing unmuted near 90 s: state %s, position %v, muted %v",
						state, r.fake.Position(), r.fake.Muted())
				}
				time.Sleep(20 * time.Millisecond)
			}
			for _, p := range r.fake.AudibleStarts() {
				if p < 89*time.Second {
					t.Errorf("sound started at %v, before the resume position", p)
				}
			}
			if snap := to.Snapshot(); snap.PositionMS < 89000 {
				t.Errorf("session position = %d ms", snap.PositionMS)
			}
			if state, _, _, _ := src.State(); state != "STOPPED" {
				t.Errorf("source state = %s", state)
			}
			if tc.seekWhenStopped {
				var afterPlay bool
				for _, a := range r.fake.Actions() {
					afterPlay = afterPlay || a == "Play"
					if afterPlay && a == "Seek" {
						t.Error("no second Seek is needed when the renderer started at the position")
					}
				}
			}
		})
	}
}

// TestTransferToRendererWithStaleState reproduces a renderer that, while
// switching to our track, still reports the duration of what it played before
// and briefly reports STOPPED while seeking. The session must not mistake that
// for the end of the track and skip to the next one.
func TestTransferToRendererWithStaleState(t *testing.T) {
	r := newRig(t, upnptest.Options{Lag: 400 * time.Millisecond, StaleDuration: true, SeekGlitch: true})
	ctx := context.Background()
	// Another app played a short item on the renderer before.
	r.fake.TakeOverFor("x-other-app:item", 20*time.Second)
	r.fake.FinishTrack()

	src := upnptest.New(upnptest.Options{Name: "Source", UDN: "uuid:00000000-0000-0000-0000-0000000000a2"})
	defer src.Close()
	if err := r.drv.Add(ctx, src.Location()); err != nil {
		t.Fatal(err)
	}
	from, _ := r.svc.Session(src.UDN)
	if err := from.Enqueue(ctx, []int64{1, 2}, playback.ModeReplace, true, 0); err != nil {
		t.Fatal(err)
	}
	eventually(t, "source playing", func() bool { return from.Snapshot().State == playback.StatePlaying })
	if err := from.Seek(ctx, 90*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := r.svc.Transfer(ctx, src.UDN, r.fake.UDN); err != nil {
		t.Fatal(err)
	}
	to, _ := r.svc.Session(r.fake.UDN)
	end := time.Now().Add(4 * time.Second)
	for time.Now().Before(end) {
		if snap := to.Snapshot(); snap.Index != 0 {
			t.Fatalf("skipped to queue index %d instead of resuming track 1", snap.Index)
		}
		time.Sleep(20 * time.Millisecond)
	}
	_, uri, _, _ := r.fake.State()
	if !strings.Contains(uri, "/stream/1?") || r.fake.Position() < 89*time.Second {
		t.Fatalf("renderer at %s, %v", uri, r.fake.Position())
	}
	if snap := to.Snapshot(); snap.State != playback.StatePlaying {
		t.Fatalf("session state %s", snap.State)
	}
}

// TestPlaceholderTrackURI reproduces a WiiM Pro Plus, which reports
// CurrentTrackURI/TrackURI as "THIRD-DLNA" while playing our stream. That must not
// detach the session, and gapless advances must still be followed.
func TestPlaceholderTrackURI(t *testing.T) {
	for _, events := range []bool{true, false} {
		t.Run(fmt.Sprintf("events=%v", events), func(t *testing.T) {
			r := newRig(t, upnptest.Options{TrackURIPlaceholder: "THIRD-DLNA", NoEvents: !events})
			ctx := context.Background()
			s, _ := r.svc.Session(r.fake.UDN)
			if err := s.Enqueue(ctx, []int64{1, 2, 3}, playback.ModeReplace, true, 0); err != nil {
				t.Fatal(err)
			}
			eventually(t, "playing", func() bool { return s.Snapshot().State == playback.StatePlaying })
			time.Sleep(1500 * time.Millisecond) // several polls and events with the placeholder
			if snap := s.Snapshot(); snap.Detached || snap.State != playback.StatePlaying {
				t.Fatalf("placeholder URI broke the session: %+v", snap)
			}
			eventually(t, "preload", func() bool { _, _, next, _ := r.fake.State(); return next != "" })
			r.fake.FinishTrack()
			eventually(t, "gapless advance", func() bool { return s.Snapshot().Index == 1 })
			if err := s.Pause(ctx); err != nil {
				t.Fatal(err)
			}
			eventually(t, "paused", func() bool { st, _, _, _ := r.fake.State(); return st == "PAUSED_PLAYBACK" })
			if err := s.Play(ctx, nil); err != nil {
				t.Fatal(err)
			}
			time.Sleep(1500 * time.Millisecond)
			if snap := s.Snapshot(); snap.Detached || snap.State != playback.StatePlaying || snap.Index != 1 {
				t.Fatalf("after resume: %+v", snap)
			}
		})
	}
}

// TestNewTrackStartsAtZero checks that the position never shows the previous
// track's position (which overshoots to 100 %) when the next track starts.
func TestNewTrackStartsAtZero(t *testing.T) {
	for _, gapless := range []bool{true, false} {
		t.Run(fmt.Sprintf("gapless=%v", gapless), func(t *testing.T) {
			r := newRig(t, upnptest.Options{NoGapless: !gapless, TrackURIPlaceholder: "THIRD-DLNA"})
			ctx := context.Background()
			s, _ := r.svc.Session(r.fake.UDN)
			if err := s.Enqueue(ctx, []int64{1, 2}, playback.ModeReplace, true, 0); err != nil {
				t.Fatal(err)
			}
			eventually(t, "playing", func() bool { return s.Snapshot().State == playback.StatePlaying })
			if err := s.Seek(ctx, 3*time.Minute+57*time.Second); err != nil {
				t.Fatal(err)
			}
			time.Sleep(1500 * time.Millisecond) // a poll reports the late position
			r.fake.FinishTrack()
			eventually(t, "next track", func() bool { return s.Snapshot().Index == 1 })
			end := time.Now().Add(2500 * time.Millisecond)
			for time.Now().Before(end) {
				if snap := s.Snapshot(); snap.Index == 1 && snap.PositionMS > 10000 {
					t.Fatalf("new track shown at %d ms of %d ms", snap.PositionMS, snap.DurationMS)
				}
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
}

func testLog(t *testing.T) zerolog.Logger {
	t.Helper()
	if os.Getenv("BRASSY_TEST_LOG") == "" {
		return zerolog.Nop()
	}
	return zerolog.New(zerolog.ConsoleWriter{Out: os.Stderr}).Level(zerolog.TraceLevel).With().Timestamp().Logger()
}

// TestTransferToWiiMLikeRenderer moves playback to a renderer that behaves like a
// WiiM Pro Plus: placeholder track URIs, the full duration as the position while
// stopped, and a short STOPPED while seeking. The session must keep showing the
// resume position and a playing state throughout, never 0:00, 100 % or stopped.
func TestTransferToWiiMLikeRenderer(t *testing.T) {
	r := newRig(t, upnptest.Options{
		Lag: 300 * time.Millisecond, TrackURIPlaceholder: "THIRD-DLNA",
		StoppedAtDuration: true, SeekGlitch: true,
	})
	ctx := context.Background()
	src := upnptest.New(upnptest.Options{Name: "Source", UDN: "uuid:00000000-0000-0000-0000-0000000000a3"})
	defer src.Close()
	if err := r.drv.Add(ctx, src.Location()); err != nil {
		t.Fatal(err)
	}
	from, _ := r.svc.Session(src.UDN)
	if err := from.Enqueue(ctx, []int64{1, 2}, playback.ModeReplace, true, 0); err != nil {
		t.Fatal(err)
	}
	eventually(t, "source playing", func() bool { return from.Snapshot().State == playback.StatePlaying })
	if err := from.Seek(ctx, 90*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := r.svc.Transfer(ctx, src.UDN, r.fake.UDN); err != nil {
		t.Fatal(err)
	}
	to, _ := r.svc.Session(r.fake.UDN)
	end := time.Now().Add(4 * time.Second)
	for time.Now().Before(end) {
		snap := to.Snapshot()
		if snap.State == playback.StateStopped || snap.Index != 0 {
			t.Fatalf("state %s at index %d while resuming", snap.State, snap.Index)
		}
		if snap.PositionMS < 89000 || snap.PositionMS > 100000 {
			t.Fatalf("position shown as %d ms while resuming at 90 s", snap.PositionMS)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if st, _, _, _ := r.fake.State(); st != "PLAYING" || r.fake.Position() < 89*time.Second || r.fake.Muted() {
		t.Fatalf("renderer %s at %v, muted %v", st, r.fake.Position(), r.fake.Muted())
	}
}

// TestWiiMLikeNextAndPause checks the two jumps seen on a WiiM Pro Plus: after
// "next", polls report the new URI with the previous track's position for a
// moment; after "pause", stale PLAYING reports and whole-second positions arrive.
// Neither may move the progress bar away from what the user expects.
func TestWiiMLikeNextAndPause(t *testing.T) {
	for _, events := range []bool{true, false} {
		t.Run(fmt.Sprintf("events=%v", events), func(t *testing.T) {
			r := newRig(t, upnptest.Options{
				Lag: 300 * time.Millisecond, TrackURIPlaceholder: "THIRD-DLNA",
				StoppedAtDuration: true, SeekGlitch: true, StalePosition: true, SeekPlays: true, NoEvents: !events,
			})
			ctx := context.Background()
			s, _ := r.svc.Session(r.fake.UDN)
			if err := s.Enqueue(ctx, []int64{1, 2}, playback.ModeReplace, true, 0); err != nil {
				t.Fatal(err)
			}
			eventually(t, "playing", func() bool { return s.Snapshot().State == playback.StatePlaying })
			if err := s.Seek(ctx, 150*time.Second); err != nil {
				t.Fatal(err)
			}
			time.Sleep(2 * time.Second)

			if err := s.Next(ctx); err != nil {
				t.Fatal(err)
			}
			end := time.Now().Add(3 * time.Second)
			for time.Now().Before(end) {
				snap := s.Snapshot()
				if snap.Index != 1 || snap.State == playback.StateStopped || snap.PositionMS > 5000 {
					t.Fatalf("after next: index %d, %s at %d ms", snap.Index, snap.State, snap.PositionMS)
				}
				time.Sleep(10 * time.Millisecond)
			}

			if err := s.Pause(ctx); err != nil {
				t.Fatal(err)
			}
			paused := s.Snapshot().PositionMS
			end = time.Now().Add(3 * time.Second)
			for time.Now().Before(end) {
				snap := s.Snapshot()
				if snap.State != playback.StatePaused || snap.PositionMS != paused {
					t.Fatalf("after pause at %d ms: %s at %d ms", paused, snap.State, snap.PositionMS)
				}
				time.Sleep(10 * time.Millisecond)
			}

			// Seeking while paused: the renderer starts playing by itself, so it must
			// be paused again; then play must run on from the sought position.
			if err := s.Seek(ctx, 30*time.Second); err != nil {
				t.Fatal(err)
			}
			end = time.Now().Add(7 * time.Second) // past the next idle poll
			for time.Now().Before(end) {
				if snap := s.Snapshot(); snap.State != playback.StatePaused || snap.PositionMS != 30000 {
					t.Fatalf("after a seek while paused: %s at %d ms", snap.State, snap.PositionMS)
				}
				time.Sleep(10 * time.Millisecond)
			}
			if st, _, _, _ := r.fake.State(); st != "PAUSED_PLAYBACK" {
				t.Fatalf("renderer %s after a seek while paused", st)
			}
			if err := s.Play(ctx, nil); err != nil {
				t.Fatal(err)
			}
			last := int64(0)
			end = time.Now().Add(3 * time.Second)
			for time.Now().Before(end) {
				snap := s.Snapshot()
				if snap.State == playback.StateStopped || snap.PositionMS < 28000 || snap.PositionMS > 34000 ||
					snap.PositionMS < last-1000 {
					t.Fatalf("after play: %s at %d ms (before: %d ms)", snap.State, snap.PositionMS, last)
				}
				last = max(last, snap.PositionMS)
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
}
