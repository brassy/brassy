package playback

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/brassy/brassy/internal/events"
	"github.com/brassy/brassy/internal/library"
	"github.com/brassy/brassy/internal/store"
)

// fakePlayer records calls and lets tests push status updates.
type fakePlayer struct {
	id      string
	gapless bool
	startAt bool // Load honours StartAt
	lastAt  time.Duration
	mu      sync.Mutex
	calls   []string
	loaded  string
	next    string
	onSeek  func(context.Context) error // the result of Seek, if set
	status  chan PlayerStatus
}

func newFake(id string, gapless bool) *fakePlayer {
	return &fakePlayer{id: id, gapless: gapless, status: make(chan PlayerStatus, 64)}
}

func (f *fakePlayer) record(c string) {
	f.mu.Lock()
	f.calls = append(f.calls, c)
	f.mu.Unlock()
}

func (f *fakePlayer) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.calls...)
}

func (f *fakePlayer) URLs() (string, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.loaded, f.next
}

func (f *fakePlayer) ID() string { return f.id }
func (f *fakePlayer) Info() PlayerInfo {
	return PlayerInfo{ID: f.id, Name: "Fake", Driver: "upnp", Address: "192.168.1.20"}
}

func (f *fakePlayer) Capabilities() Capabilities {
	return Capabilities{Gapless: f.gapless, Volume: true, Seek: true, StartAt: f.startAt}
}

func (f *fakePlayer) Load(_ context.Context, it StreamItem, autoplay bool) error {
	f.mu.Lock()
	f.loaded, f.next, f.lastAt = it.URL, "", it.StartAt
	f.mu.Unlock()
	f.record(fmt.Sprintf("load %d %v", it.TrackID, autoplay))
	return nil
}

func (f *fakePlayer) SetNext(_ context.Context, it *StreamItem) error {
	f.mu.Lock()
	if it == nil {
		f.next = ""
	} else {
		f.next = it.URL
	}
	f.mu.Unlock()
	if it == nil {
		f.record("setnext nil")
	} else {
		f.record(fmt.Sprintf("setnext %d", it.TrackID))
	}
	return nil
}
func (f *fakePlayer) Play(context.Context) error  { f.record("play"); return nil }
func (f *fakePlayer) Pause(context.Context) error { f.record("pause"); return nil }
func (f *fakePlayer) Stop(context.Context) error  { f.record("stop"); return nil }
func (f *fakePlayer) Seek(ctx context.Context, p time.Duration) error {
	f.record(fmt.Sprintf("seek %d", p.Milliseconds()))
	if f.onSeek != nil {
		return f.onSeek(ctx)
	}
	return nil
}

func (f *fakePlayer) SetVolume(_ context.Context, v int) error {
	f.record(fmt.Sprintf("volume %d", v))
	return nil
}

func (f *fakePlayer) SetMute(_ context.Context, on bool) error {
	f.record(fmt.Sprintf("mute %v", on))
	return nil
}
func (f *fakePlayer) Status() <-chan PlayerStatus { return f.status }
func (f *fakePlayer) Close() error                { return nil }

type harness struct {
	t    *testing.T
	db   *store.DB
	svc  *Service
	reg  *Registry
	stop context.CancelFunc
	ids  []int64
}

func newHarness(t *testing.T, dbPath string, tracks int) *harness {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, db: db}
	var n int
	_ = db.R.QueryRow(`SELECT COUNT(*) FROM track`).Scan(&n)
	if n == 0 {
		if _, err := db.W.Exec(`INSERT INTO library_root(id, path, name) VALUES (1, '/music', 'music')`); err != nil {
			t.Fatal(err)
		}
		if _, err := db.W.Exec(`INSERT INTO album(id, title, sort_title, album_artist, group_key, added_at, updated_at)
			VALUES (1, 'Album', 'Album', 'Artist', 'k', 0, 0)`); err != nil {
			t.Fatal(err)
		}
		for i := 1; i <= tracks; i++ {
			if _, err := db.W.Exec(`INSERT INTO track(id, root_id, path, rel_dir, size, mtime, album_id, title, artist,
				track_no, duration_ms, codec, container, mime, lossless, added_at, updated_at)
				VALUES (?, 1, ?, '', 100, 0, 1, ?, 'Artist', ?, 200000, 'flac', 'flac', 'audio/flac', 1, 0, 0)`,
				i, fmt.Sprintf("/music/%02d.flac", i), fmt.Sprintf("Track %d", i), i); err != nil {
				t.Fatal(err)
			}
		}
	}
	for i := 1; i <= tracks; i++ {
		h.ids = append(h.ids, int64(i))
	}
	pctx, cancel := context.WithCancel(context.Background())
	bus := events.New()
	h.reg = NewRegistry(db, bus, zerolog.Nop())
	if err := h.reg.Load(ctx); err != nil {
		t.Fatal(err)
	}
	h.svc = NewService(pctx, db, library.New(db), h.reg, bus, zerolog.Nop(), func(PlayerInfo) string {
		return "http://192.168.1.10:8080"
	})
	h.stop = func() {
		cancel()
		h.svc.Wait()
		db.Close()
	}
	return h
}

func (h *harness) session(p *fakePlayer) *Session {
	h.t.Helper()
	h.reg.Online(context.Background(), p)
	s, err := h.svc.Session(p.id)
	if err != nil {
		h.t.Fatal(err)
	}
	return s
}

// sync_ waits until the session has handled every status report sent so far. The
// fake's status channel is buffered, so a command can otherwise overtake reports.
func sync_(t *testing.T, s *Session) {
	t.Helper()
	for {
		queued := 0
		if err := s.do(context.Background(), func() error { queued = len(s.statusCh); return nil }); err != nil {
			t.Fatal(err)
		}
		if queued == 0 {
			return
		}
	}
}

// started reports that the player began playing uri at 0:00, as real players do
// before any later position, and ends the session's wait for that confirmation,
// so a test can then report positions as if playback had been running a while.
func started(t *testing.T, s *Session, p *fakePlayer, uri string) {
	t.Helper()
	p.status <- PlayerStatus{State: StatePlaying, URI: uri, Volume: -1}
	sync_(t, s)
	if err := s.do(context.Background(), func() error { s.expPosUntil = time.Time{}; return nil }); err != nil {
		t.Fatal(err)
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestGaplessAdvance(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "t.db"), 3)
	defer h.stop()
	p := newFake("uuid:fake", true)
	s := h.session(p)
	ctx := context.Background()

	if err := s.Enqueue(ctx, h.ids, ModeReplace, true, 0); err != nil {
		t.Fatal(err)
	}
	if snap := s.Snapshot(); snap.State != StateLoading || snap.Index != 0 {
		t.Fatalf("after enqueue: %+v", snap)
	}
	cur, _ := p.URLs()
	p.status <- PlayerStatus{State: StatePlaying, URI: cur, Volume: 30}
	waitFor(t, "preload of track 2", func() bool { _, n := p.URLs(); return n != "" })
	sync_(t, s)
	if snap := s.Snapshot(); snap.State != StatePlaying || snap.Volume != 30 || !snap.Gapless {
		t.Fatalf("playing: %+v", snap)
	}

	// The renderer switches to the preloaded URI at the track boundary.
	_, next := p.URLs()
	p.status <- PlayerStatus{State: StatePlaying, URI: next, Volume: 30}
	waitFor(t, "advance", func() bool { return s.Snapshot().Index == 1 })
	waitFor(t, "preload of track 3", func() bool {
		c := p.Calls()
		return c[len(c)-1] == "setnext 3"
	})

	// Last track: hand off to 3, then STOPPED at the end stops the session.
	_, next = p.URLs()
	p.status <- PlayerStatus{State: StatePlaying, URI: next, Volume: 30, Duration: 200 * time.Second}
	waitFor(t, "advance to 3", func() bool { return s.Snapshot().Index == 2 })
	p.status <- PlayerStatus{State: StatePlaying, URI: next, Position: 199 * time.Second, Duration: 200 * time.Second, Volume: 30}
	p.status <- PlayerStatus{State: StateStopped, URI: next, Position: 0, Volume: 30}
	waitFor(t, "stopped at the end", func() bool { return s.Snapshot().State == StateStopped })
	want := []string{"load 1 true", "setnext 2", "setnext 3"}
	got := p.Calls()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("calls = %v, want %v", got, want)
	}
}

func TestNonGaplessAdvanceAndRepeat(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "t.db"), 2)
	defer h.stop()
	p := newFake("browser:abcd", false)
	s := h.session(p)
	ctx := context.Background()
	if err := s.Enqueue(ctx, h.ids, ModeReplace, true, 1); err != nil {
		t.Fatal(err)
	}
	cur, _ := p.URLs()
	p.status <- PlayerStatus{State: StatePlaying, URI: cur, Volume: -1}
	repeat := RepeatAll
	if err := s.SetMode(ctx, nil, &repeat); err != nil {
		t.Fatal(err)
	}
	p.status <- PlayerStatus{State: StateStopped, URI: cur, Ended: true, Volume: -1}
	waitFor(t, "wrap to the first track", func() bool {
		c := p.Calls()
		return s.Snapshot().Index == 0 && c[len(c)-1] == "load 1 true"
	})

	// A user stop is not treated as the track ending.
	cur, _ = p.URLs()
	p.status <- PlayerStatus{State: StatePlaying, URI: cur, Volume: -1}
	if err := s.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	p.status <- PlayerStatus{State: StateStopped, URI: cur, Volume: -1}
	sync_(t, s)
	if snap := s.Snapshot(); snap.State != StateStopped || snap.Index != 0 {
		t.Errorf("after stop: %+v", snap)
	}
}

// An idle session must not take over what another app plays on its player: the
// WiiM Home app playing from Brassy's MediaServer (a stream URL without a session
// token) once showed up as the session playing its own current entry, with the
// other track's position.
func TestIdleSessionDetachesWhenAnotherAppPlays(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	h := newHarness(t, path, 3)
	p := newFake("uuid:idle", true)
	s := h.session(p)
	ctx := context.Background()
	if err := s.Enqueue(ctx, h.ids, ModeReplace, false, 0); err != nil {
		t.Fatal(err)
	}
	h.stop()

	h2 := newHarness(t, path, 3)
	defer h2.stop()
	if err := h2.svc.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	p2 := newFake("uuid:idle", true)
	s2 := h2.session(p2)
	before := s2.Snapshot()
	if before.State != StatePaused || before.Detached {
		t.Fatalf("restored: %+v", before)
	}
	p2.status <- PlayerStatus{
		State: StatePlaying, URI: "http://192.168.1.10:8080/stream/3",
		Position: 92 * time.Second, Duration: 200 * time.Second, Volume: -1,
	}
	waitFor(t, "detached", func() bool { return s2.Snapshot().Detached })
	snap := s2.Snapshot()
	if snap.State == StatePlaying || snap.PositionMS != before.PositionMS || snap.Index != before.Index {
		t.Errorf("idle session followed another app: state %s, index %d, position %d ms (was %d)",
			snap.State, snap.Index, snap.PositionMS, before.PositionMS)
	}
	if calls := p2.Calls(); len(calls) != 0 {
		t.Errorf("a detached session must not drive the player: %v", calls)
	}

	// The other app plays a track from this server, so clients are shown that track.
	x := snap.External
	if x == nil || x.Track == nil || x.Track.ID != 3 || x.State != StatePlaying || x.PositionMS != 92000 ||
		x.DurationMS != 200000 || x.PositionAt == 0 {
		t.Fatalf("external playback = %+v", x)
	}
	// Reports close to the running estimate don't produce updates; a pause does.
	rev := snap.Rev
	p2.status <- PlayerStatus{
		State: StatePlaying, URI: "http://192.168.1.10:8080/stream/3",
		Position: 93 * time.Second, Volume: -1,
	}
	sync_(t, s2)
	if s2.Snapshot().Rev != rev {
		t.Error("a report on schedule was published")
	}
	p2.status <- PlayerStatus{
		State: StatePaused, URI: "http://192.168.1.10:8080/stream/3",
		Position: 95 * time.Second, Volume: -1,
	}
	waitFor(t, "external pause", func() bool {
		x := s2.Snapshot().External
		return x != nil && x.State == StatePaused && x.PositionMS == 95000 && x.PositionAt == 0
	})
	// Streams from elsewhere are not shown.
	for _, uri := range []string{"http://192.168.1.99:8080/stream/3", "spotify:track:xyz"} {
		p2.status <- PlayerStatus{State: StatePlaying, URI: uri, Volume: -1}
		waitFor(t, "external cleared for "+uri, func() bool {
			snap := s2.Snapshot()
			return snap.Detached && snap.External == nil
		})
		p2.status <- PlayerStatus{State: StatePlaying, URI: "http://192.168.1.10:8080/stream/2", Volume: -1}
		waitFor(t, "external track 2", func() bool {
			x := s2.Snapshot().External
			return x != nil && x.Track.ID == 2
		})
	}
	// Taking the player back ends it.
	if err := s2.Play(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if snap := s2.Snapshot(); snap.Detached || snap.External != nil {
		t.Errorf("after Play: detached %v, external %+v", snap.Detached, snap.External)
	}
}

// A saved position at or past the end of the current track (left by an older bug
// that copied another track's position) restores as 0:00, not as a finished track.
func TestRestoreDropsPositionPastTheEnd(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	h := newHarness(t, path, 2)
	p := newFake("uuid:pastend", true)
	s := h.session(p)
	ctx := context.Background()
	if err := s.Enqueue(ctx, h.ids, ModeReplace, false, 1); err != nil {
		t.Fatal(err)
	}
	h.stop()
	db, err := store.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	// The tracks are 200 s long.
	if _, err := db.W.Exec(`UPDATE session SET position_ms = 250000 WHERE device_id = 'uuid:pastend'`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	h2 := newHarness(t, path, 2)
	defer h2.stop()
	if err := h2.svc.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	s2, err := h2.svc.Session("uuid:pastend")
	if err != nil {
		t.Fatal(err)
	}
	if _, idx, pos, _ := s2.TrackIDs(ctx); idx != 1 || pos != 0 {
		t.Errorf("restored index %d at %v, want index 1 at 0", idx, pos)
	}
}

func TestDetachOnForeignURI(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "t.db"), 2)
	defer h.stop()
	p := newFake("uuid:wiim", true)
	s := h.session(p)
	ctx := context.Background()
	if err := s.Enqueue(ctx, h.ids, ModeReplace, true, 0); err != nil {
		t.Fatal(err)
	}
	cur, _ := p.URLs()
	p.status <- PlayerStatus{State: StatePlaying, URI: cur, Volume: 20}
	waitFor(t, "playing", func() bool { return s.Snapshot().State == StatePlaying })
	// Another app takes over the renderer.
	p.status <- PlayerStatus{State: StatePlaying, URI: "spotify:track:xyz", Volume: 25}
	waitFor(t, "detached", func() bool { return s.Snapshot().Detached })
	calls := len(p.Calls())
	p.status <- PlayerStatus{State: StateStopped, URI: "spotify:track:xyz", Volume: 26}
	sync_(t, s)
	if len(p.Calls()) != calls {
		t.Error("a detached session must not drive the player")
	}
	if snap := s.Snapshot(); snap.Volume != 26 || snap.State != StateStopped {
		t.Errorf("detached snapshot: %+v", snap)
	}
	// Play re-attaches.
	if err := s.Play(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if snap := s.Snapshot(); snap.Detached {
		t.Error("play should re-attach")
	}
}

func TestQueueEditing(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "t.db"), 5)
	defer h.stop()
	p := newFake("uuid:q", false)
	s := h.session(p)
	ctx := context.Background()
	order := func() []int64 {
		ids, _, _, _ := s.TrackIDs(ctx)
		return ids
	}
	if err := s.Enqueue(ctx, []int64{1, 2, 3}, ModeReplace, false, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.Enqueue(ctx, []int64{4}, ModeAppend, false, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.Enqueue(ctx, []int64{5}, ModeNext, false, 0); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(order()); got != "[1 5 2 3 4]" {
		t.Fatalf("order = %s", got)
	}
	if err := s.Move(ctx, 4, 0); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(order()); got != "[4 1 5 2 3]" || s.Snapshot().Index != 1 {
		t.Fatalf("after move: %s index=%d", got, s.Snapshot().Index)
	}
	if err := s.Remove(ctx, []int{0, 1}); err != nil { // removes 4 and the current track 1
		t.Fatal(err)
	}
	if got := fmt.Sprint(order()); got != "[5 2 3]" || s.Snapshot().Index != 0 {
		t.Fatalf("after remove: %s index=%d", got, s.Snapshot().Index)
	}
	on, off := true, false
	if err := s.SetMode(ctx, &on, nil); err != nil {
		t.Fatal(err)
	}
	if ids := order(); ids[0] != 5 || len(ids) != 3 {
		t.Fatalf("shuffle moved the current track: %v", ids)
	}
	if err := s.SetMode(ctx, &off, nil); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(order()); got != "[5 2 3]" {
		t.Fatalf("unshuffle = %s", got)
	}
	page, err := s.Queue(ctx, 1, 10)
	if err != nil || page.Total != 3 || len(page.Items) != 2 || page.Items[0].Track.Title != "Track 2" {
		t.Fatalf("page = %+v, %v", page, err)
	}
	if err := s.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	if snap := s.Snapshot(); snap.QueueLength != 0 || snap.Index != -1 {
		t.Fatalf("after clear: %+v", snap)
	}
}

// After a restart, a gapless renderer may already have moved on to the track that
// was preloaded before shutdown. The restored session follows it rather than showing
// the old track with the renderer's position.
func TestRestoreFollowsRendererThatMovedOn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	h := newHarness(t, path, 4)
	p := newFake("uuid:moved", true)
	s := h.session(p)
	ctx := context.Background()
	if err := s.Enqueue(ctx, h.ids, ModeReplace, true, 0); err != nil {
		t.Fatal(err)
	}
	cur, _ := p.URLs()
	started(t, s, p, cur)
	waitFor(t, "preload of track 2", func() bool { _, n := p.URLs(); return n != "" })
	_, preloaded := p.URLs()
	h.stop()

	h2 := newHarness(t, path, 4)
	defer h2.stop()
	if err := h2.svc.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	p2 := newFake("uuid:moved", true)
	s2 := h2.session(p2)
	if snap := s2.Snapshot(); snap.Index != 0 {
		t.Fatalf("restored index = %d, want 0", snap.Index)
	}
	// After a gapless switch, a WiiM keeps reporting the previous track's duration;
	// the scanned one (200 s) must win.
	p2.status <- PlayerStatus{
		State: StatePlaying, URI: preloaded, Position: 30 * time.Second,
		Duration: 25 * time.Second, Volume: -1,
	}
	waitFor(t, "session follows the renderer", func() bool { return s2.Snapshot().Index == 1 })
	snap := s2.Snapshot()
	if snap.State != StatePlaying || snap.Track == nil || snap.Track.ID != 2 ||
		snap.PositionMS < 30000 || snap.PositionMS > 32000 || snap.DurationMS != 200000 {
		t.Fatalf("after following: state=%s track=%v pos=%d dur=%d", snap.State, snap.Track, snap.PositionMS,
			snap.DurationMS)
	}
	waitFor(t, "preload of track 3", func() bool {
		c := p2.Calls()
		return len(c) > 0 && c[len(c)-1] == "setnext 3"
	})
	// New stream URLs must not repeat any the renderer may still hold.
	if _, next := p2.URLs(); SameStream(next, preloaded) || next == "" {
		t.Errorf("new preload %q reuses or lacks a URL (old %q)", next, preloaded)
	}
	if strings.Contains(fmt.Sprint(p2.Calls()), "load") {
		t.Errorf("following the renderer must not reload it: %v", p2.Calls())
	}
}

func TestPersistAndRestore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	h := newHarness(t, path, 4)
	p := newFake("uuid:persist", false)
	s := h.session(p)
	ctx := context.Background()
	if err := s.Enqueue(ctx, []int64{3, 1, 4, 2}, ModeReplace, true, 2); err != nil {
		t.Fatal(err)
	}
	cur, _ := p.URLs()
	started(t, s, p, cur)
	p.status <- PlayerStatus{State: StatePlaying, URI: cur, Position: 42 * time.Second, Volume: -1}
	sync_(t, s) // started() already shows playing; wait for this report
	h.stop()    // simulates shutdown: actors persist their state

	h2 := newHarness(t, path, 4)
	defer h2.stop()
	if err := h2.svc.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	s2, err := h2.svc.Session("uuid:persist")
	if err != nil {
		t.Fatal(err)
	}
	ids, idx, pos, _ := s2.TrackIDs(ctx)
	if fmt.Sprint(ids) != "[3 1 4 2]" || idx != 2 || pos < 42*time.Second || pos > 44*time.Second {
		t.Fatalf("restored queue=%v index=%d pos=%v", ids, idx, pos)
	}
	snap := s2.Snapshot()
	if snap.State != StatePaused || snap.Online || snap.Track == nil || snap.Track.ID != 4 {
		t.Fatalf("restored snapshot: %+v", snap)
	}
	// Resuming on the player reloads the track and seeks to the saved position.
	p2 := newFake("uuid:persist", false)
	h2.reg.Online(ctx, p2)
	waitFor(t, "player attached", func() bool { return s2.Snapshot().Online })
	if err := s2.Play(ctx, nil); err != nil {
		t.Fatal(err)
	}
	// The saved position is restored once the player reports it is playing.
	if snap := s2.Snapshot(); snap.PositionMS < 42000 {
		t.Errorf("resume position shown before the seek: %d ms", snap.PositionMS)
	}
	loaded, _ := p2.URLs()
	p2.status <- PlayerStatus{State: StatePlaying, URI: loaded, Volume: -1}
	// The player is muted while it starts, so the start of the track is never heard.
	waitFor(t, "deferred seek and unmute", func() bool { return len(p2.Calls()) == 4 })
	calls := p2.Calls()
	var seekMS int
	if len(calls) != 4 || calls[0] != "mute true" || calls[1] != "load 4 true" || calls[3] != "mute false" {
		t.Fatalf("resume calls = %v", calls)
	}
	calls = calls[1:]
	if _, err := fmt.Sscanf(calls[1], "seek %d", &seekMS); err != nil || seekMS < 42000 || seekMS > 44000 {
		t.Errorf("resume seek = %q", calls[1])
	}
}

func TestStreamURL(t *testing.T) {
	u := StreamURL("http://192.168.1.10:8080/", 42, "tok", 7)
	if u != "http://192.168.1.10:8080/stream/42?s=tok&n=7" {
		t.Fatal(u)
	}
	id, tok, seq, ok := ParseStreamURL(u)
	if !ok || id != 42 || tok != "tok" || seq != 7 {
		t.Fatalf("parse: %d %s %d %v", id, tok, seq, ok)
	}
	if _, _, _, ok := ParseStreamURL("x-rincon:foo"); ok {
		t.Error("foreign URI parsed")
	}
}

func TestStaleReportsAfterCommands(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "t.db"), 2)
	defer h.stop()
	p := newFake("uuid:stale", true)
	s := h.session(p)
	ctx := context.Background()
	if err := s.Enqueue(ctx, h.ids, ModeReplace, true, 0); err != nil {
		t.Fatal(err)
	}
	cur, _ := p.URLs()
	started(t, s, p, cur)
	p.status <- PlayerStatus{State: StatePlaying, URI: cur, Position: 10 * time.Second, Volume: 30}
	sync_(t, s) // started() already shows playing; wait for this report

	// A poll that still shows the pre-pause state must not flip the UI back to playing.
	if err := s.Pause(ctx); err != nil {
		t.Fatal(err)
	}
	p.status <- PlayerStatus{State: StatePlaying, URI: cur, Position: 11 * time.Second, Volume: 30}
	sync_(t, s)
	if st := s.Snapshot().State; st != StatePaused {
		t.Fatalf("stale PLAYING report flipped the state to %s", st)
	}
	p.status <- PlayerStatus{State: StatePaused, URI: cur, Position: 11 * time.Second, Volume: 30}
	sync_(t, s)

	// A seek while paused is kept until Play; the renderer still reports the old
	// position meanwhile, which must not move the bar.
	if err := s.Seek(ctx, 120*time.Second); err != nil {
		t.Fatal(err)
	}
	p.status <- PlayerStatus{State: StatePaused, URI: cur, Position: 11 * time.Second, Volume: 30}
	sync_(t, s)
	if pos := s.Snapshot().PositionMS; pos != 120000 {
		t.Fatalf("old position report moved the position to %d ms", pos)
	}
	for _, c := range p.Calls() {
		if strings.HasPrefix(c, "seek") {
			t.Fatalf("seek sent while paused: %v", p.Calls())
		}
	}

	// Volume: the old value echoed back right after SetVolume is ignored.
	if err := s.SetVolume(ctx, 60); err != nil {
		t.Fatal(err)
	}
	p.status <- PlayerStatus{State: StatePaused, URI: cur, Position: 130 * time.Second, Volume: 30}
	sync_(t, s)
	if v := s.Snapshot().Volume; v != 60 {
		t.Fatalf("stale volume report: %d", v)
	}
	p.status <- PlayerStatus{State: StatePaused, URI: cur, Position: 130 * time.Second, Volume: 60}
	p.status <- PlayerStatus{State: StatePaused, URI: cur, Position: 130 * time.Second, Volume: 45}
	sync_(t, s)
	if v := s.Snapshot().Volume; v != 45 {
		t.Fatalf("volume changed on the device was not adopted: %d", v)
	}

	// Revisions only increase.
	a := s.Snapshot().Rev
	if err := s.Play(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if b := s.Snapshot().Rev; b <= a {
		t.Fatalf("rev did not increase: %d -> %d", a, b)
	}
}

func TestWholeSecondPositionsDoNotJumpBack(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "t.db"), 1)
	defer h.stop()
	p := newFake("uuid:jitter", false)
	s := h.session(p)
	ctx := context.Background()
	if err := s.Enqueue(ctx, h.ids, ModeReplace, true, 0); err != nil {
		t.Fatal(err)
	}
	cur, _ := p.URLs()
	started(t, s, p, cur)
	p.status <- PlayerStatus{State: StatePlaying, URI: cur, Position: 10 * time.Second, Volume: -1}
	sync_(t, s)
	time.Sleep(700 * time.Millisecond)
	// Truncated to whole seconds, the renderer still says 10 s although 10.7 s have played.
	p.status <- PlayerStatus{State: StatePlaying, URI: cur, Position: 10 * time.Second, Volume: -1}
	sync_(t, s)
	if pos := s.Snapshot().PositionMS; pos < 10600 {
		t.Fatalf("position jumped back to %d ms", pos)
	}
	// A large difference (seek from another app) is still adopted.
	p.status <- PlayerStatus{State: StatePlaying, URI: cur, Position: 60 * time.Second, Volume: -1}
	sync_(t, s)
	if pos := s.Snapshot().PositionMS; pos < 60000 || pos > 61000 {
		t.Fatalf("resync failed: %d ms", pos)
	}
}

func TestTransferMovesPlayback(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "t.db"), 3)
	defer h.stop()
	ctx := context.Background()
	from := newFake("browser:abcd", false)
	to := newFake("uuid:target", true)
	src := h.session(from)
	dst := h.session(to)
	if err := src.Enqueue(ctx, h.ids, ModeReplace, true, 1); err != nil {
		t.Fatal(err)
	}
	cur, _ := from.URLs()
	started(t, src, from, cur)
	from.status <- PlayerStatus{State: StatePlaying, URI: cur, Position: 30 * time.Second, Volume: -1}
	sync_(t, src) // started() already shows playing; wait for this report

	if err := h.svc.Transfer(ctx, from.id, to.id); err != nil {
		t.Fatal(err)
	}
	loaded, _ := to.URLs()
	to.status <- PlayerStatus{State: StatePlaying, URI: loaded, Volume: -1}
	waitFor(t, "deferred seek", func() bool {
		for _, c := range to.Calls() {
			if strings.HasPrefix(c, "seek") {
				return true
			}
		}
		return false
	})
	if c := from.Calls(); c[len(c)-1] != "stop" {
		t.Errorf("source not stopped: %v", c)
	}
	waitFor(t, "unmute", func() bool {
		c := to.Calls()
		return c[len(c)-1] == "mute false"
	})
	calls := to.Calls()
	if len(calls) < 3 || calls[0] != "mute true" || calls[1] != "load 2 true" ||
		!strings.HasPrefix(calls[2], "seek 3") {
		t.Errorf("target calls = %v", calls)
	}
	if snap := dst.Snapshot(); snap.QueueLength != 3 || snap.Index != 1 {
		t.Errorf("target session: %+v", snap)
	}
}

func TestTransferKeepsOriginalOrder(t *testing.T) {
	// Enough tracks that a shuffle practically never leaves them in order.
	h := newHarness(t, filepath.Join(t.TempDir(), "t.db"), 20)
	defer h.stop()
	ctx := context.Background()
	from := newFake("uuid:from", false)
	to := newFake("uuid:to", false)
	src := h.session(from)
	dst := h.session(to)
	if err := src.Enqueue(ctx, h.ids, ModeReplace, false, 0); err != nil {
		t.Fatal(err)
	}
	on, off := true, false
	if err := src.SetMode(ctx, &on, nil); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.Transfer(ctx, from.id, to.id); err != nil {
		t.Fatal(err)
	}
	if err := dst.SetMode(ctx, &off, nil); err != nil {
		t.Fatal(err)
	}
	got, _, _, err := dst.TrackIDs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(got) != fmt.Sprint(h.ids) {
		t.Errorf("unshuffled order = %v, want %v", got, h.ids)
	}
}

func TestTransferFromPausedStartsPlayback(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "t.db"), 2)
	defer h.stop()
	ctx := context.Background()
	from := newFake("browser:paused", false)
	to := newFake("uuid:target2", false)
	src := h.session(from)
	h.session(to)
	if err := src.Enqueue(ctx, h.ids, ModeReplace, true, 0); err != nil {
		t.Fatal(err)
	}
	cur, _ := from.URLs()
	from.status <- PlayerStatus{State: StatePlaying, URI: cur, Volume: -1}
	waitFor(t, "playing", func() bool { return src.Snapshot().State == StatePlaying })
	if err := src.Pause(ctx); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.Transfer(ctx, from.id, to.id); err != nil {
		t.Fatal(err)
	}
	if c := to.Calls(); len(c) == 0 || c[0] != "load 1 true" {
		t.Errorf("target calls = %v", c)
	}
}

func TestSameStream(t *testing.T) {
	a := "http://192.168.1.10:8080/stream/5?s=tok&n=3"
	for b, want := range map[string]bool{
		a: true,
		"http://192.168.1.10:8080/stream/5?s=tok&amp;n=3": true, // XML entity left in
		"http://192.168.1.10:8080/stream/5?n=3&s=tok":     true, // parameter order
		"http://192.168.1.10:8080/stream/5?s=tok&n=4":     false,
		"THIRD-DLNA": false,
	} {
		if got := SameStream(a, b); got != want {
			t.Errorf("SameStream(%q) = %v, want %v", b, got, want)
		}
	}
	if hasScheme("THIRD-DLNA") || !hasScheme("spotify:track:x") || !hasScheme(a) {
		t.Error("hasScheme")
	}
}

func TestPlaceholderURIDoesNotDetach(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "t.db"), 2)
	defer h.stop()
	p := newFake("uuid:placeholder", false)
	s := h.session(p)
	ctx := context.Background()
	if err := s.Enqueue(ctx, h.ids, ModeReplace, true, 0); err != nil {
		t.Fatal(err)
	}
	cur, _ := p.URLs()
	p.status <- PlayerStatus{State: StatePlaying, URI: cur, Volume: -1}
	p.status <- PlayerStatus{State: StatePlaying, URI: "THIRD-DLNA", Volume: -1}
	sync_(t, s)
	if snap := s.Snapshot(); snap.Detached || snap.State != StatePlaying {
		t.Fatalf("placeholder detached the session: %+v", snap)
	}
}

func TestPauseDoesNotJumpBack(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "t.db"), 1)
	defer h.stop()
	p := newFake("uuid:pause", false)
	s := h.session(p)
	ctx := context.Background()
	if err := s.Enqueue(ctx, h.ids, ModeReplace, true, 0); err != nil {
		t.Fatal(err)
	}
	cur, _ := p.URLs()
	started(t, s, p, cur)
	p.status <- PlayerStatus{State: StatePlaying, URI: cur, Position: 10 * time.Second, Volume: -1}
	sync_(t, s)
	time.Sleep(700 * time.Millisecond)
	if err := s.Pause(ctx); err != nil {
		t.Fatal(err)
	}
	paused := s.Snapshot().PositionMS
	// The renderer reports the whole second it paused in.
	p.status <- PlayerStatus{State: StatePaused, URI: cur, Position: 10 * time.Second, Volume: -1}
	sync_(t, s)
	if pos := s.Snapshot().PositionMS; pos != paused || pos < 10600 {
		t.Fatalf("pause jumped from %d ms to %d ms", paused, pos)
	}
	// A real move while paused (seek from another app) is still adopted.
	p.status <- PlayerStatus{State: StatePaused, URI: cur, Position: 30 * time.Second, Volume: -1}
	sync_(t, s)
	if pos := s.Snapshot().PositionMS; pos != 30000 {
		t.Fatalf("position after a move while paused = %d ms", pos)
	}
}

// TestResumeIgnoresPreviousItem reproduces moving playback to a WiiM Pro Plus that
// was paused on a stream from before a restart. While loading, it still reports
// that stream as PAUSED, then STOPPED with the new URI and the full duration as its
// position, and finally PLAYING from 0:00. The resume position must survive all
// of that and the deferred seek must still be sent.
func TestResumeIgnoresPreviousItem(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "t.db"), 2)
	defer h.stop()
	ctx := context.Background()
	from := newFake("browser:resume", false)
	to := newFake("uuid:resume", false)
	src := h.session(from)
	dst := h.session(to)
	if err := src.Enqueue(ctx, h.ids, ModeReplace, true, 0); err != nil {
		t.Fatal(err)
	}
	cur, _ := from.URLs()
	started(t, src, from, cur)
	from.status <- PlayerStatus{State: StatePlaying, URI: cur, Position: 60 * time.Second, Volume: -1}
	sync_(t, src) // started() already shows playing; wait for this report

	if err := h.svc.Transfer(ctx, from.id, to.id); err != nil {
		t.Fatal(err)
	}
	if snap := dst.Snapshot(); snap.State != StateLoading || snap.PositionMS < 60000 {
		t.Fatalf("while loading: state %s at %d ms, want the resume position", snap.State, snap.PositionMS)
	}
	loaded, _ := to.URLs()
	old := "http://192.168.1.10:8080/stream/1?s=0123456789ab&n=7"
	to.status <- PlayerStatus{State: StatePaused, URI: old, Position: 129 * time.Second, Volume: -1}
	to.status <- PlayerStatus{State: StateStopped, URI: loaded, Position: 200 * time.Second, Volume: -1}
	to.status <- PlayerStatus{State: StatePlaying, URI: loaded, Volume: -1}
	sync_(t, dst)
	var sought bool
	for _, c := range to.Calls() {
		sought = sought || strings.HasPrefix(c, "seek 6")
	}
	if !sought {
		t.Fatalf("resume position lost: calls = %v", to.Calls())
	}
	// Until the renderer confirms the position, it is shown loading there.
	if snap := dst.Snapshot(); snap.State != StateLoading || snap.PositionMS < 60000 || snap.Index != 0 {
		t.Fatalf("after start: %+v", snap)
	}

	// The seek makes the renderer stop for a moment, again reporting the full
	// duration, then play from where it was before the seek took effect.
	to.status <- PlayerStatus{State: StateStopped, URI: loaded, Position: 200 * time.Second, Volume: -1}
	to.status <- PlayerStatus{State: StatePlaying, URI: loaded, Position: 200 * time.Second, Volume: -1}
	to.status <- PlayerStatus{State: StatePlaying, URI: loaded, Volume: -1}
	sync_(t, dst)
	if snap := dst.Snapshot(); snap.State != StateLoading || snap.PositionMS < 60000 || snap.PositionMS > 70000 {
		t.Fatalf("during the seek: state %s at %d ms", snap.State, snap.PositionMS)
	}
	to.status <- PlayerStatus{State: StatePlaying, URI: loaded, Position: 61 * time.Second, Volume: -1}
	sync_(t, dst)
	if snap := dst.Snapshot(); snap.State != StatePlaying || snap.PositionMS < 60000 || snap.PositionMS > 63000 {
		t.Fatalf("after the seek: state %s at %d ms", snap.State, snap.PositionMS)
	}
}

// TestStopReportingDurationIsNotTheEnd: a WiiM Pro Plus reports the full track
// duration as its position whenever it is stopped. A stop in the middle of a
// track (from its own app, for example) must not skip to the next track.
func TestStopReportingDurationIsNotTheEnd(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "t.db"), 2)
	defer h.stop()
	ctx := context.Background()
	p := newFake("uuid:stopdur", false)
	s := h.session(p)
	if err := s.Enqueue(ctx, h.ids, ModeReplace, true, 0); err != nil {
		t.Fatal(err)
	}
	cur, _ := p.URLs()
	started(t, s, p, cur)
	p.status <- PlayerStatus{State: StatePlaying, URI: cur, Position: 30 * time.Second, Volume: -1}
	p.status <- PlayerStatus{State: StateStopped, URI: cur, Position: 200 * time.Second, Volume: -1}
	sync_(t, s)
	if snap := s.Snapshot(); snap.State != StateStopped || snap.Index != 0 {
		t.Fatalf("snapshot = %+v", snap)
	}
	if c := p.Calls(); len(c) != 1 {
		t.Errorf("calls = %v", c)
	}

	// A real end is still detected from our own estimate.
	if err := s.Play(ctx, nil); err != nil {
		t.Fatal(err)
	}
	cur, _ = p.URLs()
	started(t, s, p, cur)
	p.status <- PlayerStatus{State: StatePlaying, URI: cur, Position: 199 * time.Second, Volume: -1}
	p.status <- PlayerStatus{State: StateStopped, URI: cur, Position: 200 * time.Second, Volume: -1}
	waitFor(t, "advance to the next track", func() bool { return s.Snapshot().Index == 1 })
}

// TestPauseHoldsPosition covers the other ways a WiiM moved the bar on pause: the
// whole second it reports can be ahead of our estimate, a poll that started
// before the pause can still answer PLAYING after the pause was confirmed, and a
// pause from the device's own app must freeze where the bar was.
func TestPauseHoldsPosition(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "t.db"), 1)
	defer h.stop()
	p := newFake("uuid:hold", false)
	s := h.session(p)
	ctx := context.Background()
	if err := s.Enqueue(ctx, h.ids, ModeReplace, true, 0); err != nil {
		t.Fatal(err)
	}
	cur, _ := p.URLs()
	started(t, s, p, cur)
	p.status <- PlayerStatus{State: StatePlaying, URI: cur, Position: 10 * time.Second, Volume: -1}
	sync_(t, s)
	time.Sleep(300 * time.Millisecond)
	if err := s.Pause(ctx); err != nil {
		t.Fatal(err)
	}
	paused := s.Snapshot().PositionMS
	p.status <- PlayerStatus{State: StatePaused, URI: cur, Position: 11 * time.Second, Volume: -1}
	p.status <- PlayerStatus{State: StatePlaying, URI: cur, Position: 10 * time.Second, Volume: -1}
	sync_(t, s)
	if snap := s.Snapshot(); snap.State != StatePaused || snap.PositionMS != paused {
		t.Fatalf("paused at %d ms, now %s at %d ms", paused, snap.State, snap.PositionMS)
	}

	// Resume, then pause from the device's own app.
	time.Sleep(settleGrace)
	if err := s.Play(ctx, nil); err != nil {
		t.Fatal(err)
	}
	p.status <- PlayerStatus{State: StatePlaying, URI: cur, Position: 10 * time.Second, Volume: -1}
	sync_(t, s)
	time.Sleep(settleGrace + 300*time.Millisecond)
	before := s.Snapshot().PositionMS
	p.status <- PlayerStatus{State: StatePaused, URI: cur, Position: time.Duration(before/1000) * time.Second, Volume: -1}
	sync_(t, s)
	if snap := s.Snapshot(); snap.State != StatePaused || snap.PositionMS < before {
		t.Fatalf("paused on the device at %d ms, shown at %d ms", before, snap.PositionMS)
	}
}

// TestPauseIgnoresStaleFirstReport replays a WiiM Pro Plus log: after Pause, the
// first PAUSED report carries a position from well over a second before, and the
// accurate one follows. Neither may move the bar from where the user paused.
func TestPauseIgnoresStaleFirstReport(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "t.db"), 1)
	defer h.stop()
	p := newFake("uuid:stalepause", false)
	s := h.session(p)
	ctx := context.Background()
	if err := s.Enqueue(ctx, h.ids, ModeReplace, true, 0); err != nil {
		t.Fatal(err)
	}
	cur, _ := p.URLs()
	started(t, s, p, cur)
	p.status <- PlayerStatus{State: StatePlaying, URI: cur, Position: 12 * time.Second, Volume: -1}
	sync_(t, s)
	time.Sleep(1700 * time.Millisecond)
	if err := s.Pause(ctx); err != nil {
		t.Fatal(err)
	}
	paused := s.Snapshot().PositionMS
	p.status <- PlayerStatus{State: StatePaused, URI: cur, Position: 12 * time.Second, Volume: -1}
	p.status <- PlayerStatus{State: StatePaused, URI: cur, Position: 13 * time.Second, Volume: -1}
	sync_(t, s)
	if pos := s.Snapshot().PositionMS; pos != paused {
		t.Fatalf("paused at %d ms, then shown at %d ms", paused, pos)
	}
}

// TestPlayAfterSeekWhilePaused: after seeking while paused, a WiiM's first reports
// once playing again carry the old position, 0:00 or the track's duration. The
// bar must stay at the sought position until the renderer reports playing
// there, then run on from it without jumping.
func TestPlayAfterSeekWhilePaused(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "t.db"), 1)
	defer h.stop()
	p := newFake("uuid:pauseseek", false)
	s := h.session(p)
	ctx := context.Background()
	if err := s.Enqueue(ctx, h.ids, ModeReplace, true, 0); err != nil {
		t.Fatal(err)
	}
	cur, _ := p.URLs()
	started(t, s, p, cur)
	p.status <- PlayerStatus{State: StatePlaying, URI: cur, Position: 10 * time.Second, Volume: -1}
	sync_(t, s)
	if err := s.Pause(ctx); err != nil {
		t.Fatal(err)
	}
	p.status <- PlayerStatus{State: StatePaused, URI: cur, Position: 10 * time.Second, Volume: -1}
	if err := s.Seek(ctx, 90*time.Second+400*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	p.status <- PlayerStatus{State: StatePaused, URI: cur, Position: 90 * time.Second, Volume: -1}
	sync_(t, s)

	if err := s.Play(ctx, nil); err != nil {
		t.Fatal(err)
	}
	for _, pos := range []time.Duration{10 * time.Second, 0, 200 * time.Second} {
		p.status <- PlayerStatus{State: StatePlaying, URI: cur, Position: pos, Volume: -1}
	}
	p.status <- PlayerStatus{State: StatePaused, URI: cur, Position: 90 * time.Second, Volume: -1}
	p.status <- PlayerStatus{State: StateStopped, URI: cur, Position: 200 * time.Second, Volume: -1}
	sync_(t, s)
	// Shown loading at the sought position, which is sought once playing.
	if snap := s.Snapshot(); snap.State != StateLoading || snap.PositionMS != 90400 || snap.PositionAt != 0 {
		t.Fatalf(
			"before the renderer confirmed: %s at %d ms (sampled at %d)",
			snap.State,
			snap.PositionMS,
			snap.PositionAt,
		)
	}
	if !strings.Contains(strings.Join(p.Calls(), ","), "play,seek 90400") {
		t.Fatalf("calls = %v", p.Calls())
	}
	p.status <- PlayerStatus{State: StatePlaying, URI: cur, Position: 90 * time.Second, Volume: -1}
	sync_(t, s)
	if snap := s.Snapshot(); snap.State != StatePlaying || snap.PositionMS < 90400 || snap.PositionMS > 91000 {
		t.Fatalf("after the renderer confirmed: %s at %d ms", snap.State, snap.PositionMS)
	}
}

// TestSeekWhilePausedStaysPaused: a WiiM Pro Plus starts playing when it seeks
// while paused, so a seek while paused is kept until Play, then performed while
// playing (muted until it has happened).
func TestSeekWhilePausedStaysPaused(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "t.db"), 1)
	defer h.stop()
	p := newFake("uuid:seekpaused", false)
	s := h.session(p)
	ctx := context.Background()
	if err := s.Enqueue(ctx, h.ids, ModeReplace, true, 0); err != nil {
		t.Fatal(err)
	}
	cur, _ := p.URLs()
	started(t, s, p, cur)
	p.status <- PlayerStatus{State: StatePlaying, URI: cur, Position: 95 * time.Second, Volume: -1}
	sync_(t, s)
	if err := s.Pause(ctx); err != nil {
		t.Fatal(err)
	}
	p.status <- PlayerStatus{State: StatePaused, URI: cur, Position: 95 * time.Second, Volume: -1}
	sync_(t, s)

	if err := s.Seek(ctx, 179500*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	p.status <- PlayerStatus{State: StatePaused, URI: cur, Position: 95 * time.Second, Volume: -1}
	sync_(t, s)
	if snap := s.Snapshot(); snap.State != StatePaused || snap.PositionMS != 179500 {
		t.Fatalf("after the seek: %s at %d ms", snap.State, snap.PositionMS)
	}
	if c := p.Calls(); c[len(c)-1] != "pause" {
		t.Fatalf("a seek while paused must not reach the renderer before Play: %v", c)
	}

	// Play mutes, plays and seeks once the renderer reports playing (at the old
	// position), like resuming after a move.
	if err := s.Play(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if c := p.Calls(); len(c) < 2 || c[len(c)-2] != "mute true" || c[len(c)-1] != "play" {
		t.Fatalf("calls on play = %v", c)
	}
	p.status <- PlayerStatus{State: StatePaused, URI: cur, Position: 95 * time.Second, Volume: -1}
	p.status <- PlayerStatus{State: StatePlaying, URI: cur, Position: 95 * time.Second, Volume: -1}
	sync_(t, s)
	if c := p.Calls(); c[len(c)-1] != "seek 179500" {
		t.Fatalf("calls after the renderer started = %v", c)
	}
	if snap := s.Snapshot(); snap.PositionMS != 179500 {
		t.Fatalf("old position shown after play: %d ms", snap.PositionMS)
	}
	waitFor(t, "unmute", func() bool { c := p.Calls(); return c[len(c)-1] == "mute false" })
	// The renderer lands 2.5 s early: shown playing, held at the target until it
	// catches up, never jumping back.
	p.status <- PlayerStatus{State: StatePlaying, URI: cur, Position: 177 * time.Second, Volume: -1}
	sync_(t, s)
	if snap := s.Snapshot(); snap.State != StatePlaying || snap.PositionMS != 179500 || snap.PositionAt != 0 {
		t.Fatalf(
			"landed early: %s at %d ms (sampled at %d), want held at 179.5 s",
			snap.State,
			snap.PositionMS,
			snap.PositionAt,
		)
	}
	p.status <- PlayerStatus{State: StatePlaying, URI: cur, Position: 178 * time.Second, Volume: -1}
	sync_(t, s)
	if snap := s.Snapshot(); snap.PositionMS != 179500 || snap.PositionAt != 0 {
		t.Fatalf("still catching up: %d ms (sampled at %d)", snap.PositionMS, snap.PositionAt)
	}
	p.status <- PlayerStatus{State: StatePlaying, URI: cur, Position: 179 * time.Second, Volume: -1}
	sync_(t, s)
	if snap := s.Snapshot(); snap.PositionMS < 179500 || snap.PositionAt == 0 {
		t.Fatalf("caught up: %d ms (sampled at %d), want running from 179.5 s", snap.PositionMS, snap.PositionAt)
	}
}

// TestSeekAfterRestartWhilePaused replays a WiiM Pro Plus log: after Brassy
// restarts, the renderer still holds our stream, paused, and keeps reporting its
// old position. A seek made in the restored session must not be undone by those
// reports, and Play must start at the sought position.
func TestSeekAfterRestartWhilePaused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	h := newHarness(t, path, 2)
	p := newFake("uuid:restartseek", false)
	s := h.session(p)
	ctx := context.Background()
	if err := s.Enqueue(ctx, h.ids, ModeReplace, true, 0); err != nil {
		t.Fatal(err)
	}
	old, _ := p.URLs()
	started(t, s, p, old)
	p.status <- PlayerStatus{State: StatePlaying, URI: old, Position: 100 * time.Second, Volume: -1}
	sync_(t, s)
	if err := s.Pause(ctx); err != nil {
		t.Fatal(err)
	}
	h.stop()

	h2 := newHarness(t, path, 2)
	defer h2.stop()
	if err := h2.svc.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	s2, _ := h2.svc.Session("uuid:restartseek")
	p2 := newFake("uuid:restartseek", false)
	h2.reg.Online(ctx, p2)
	waitFor(t, "player attached", func() bool { return s2.Snapshot().Online })
	p2.status <- PlayerStatus{State: StatePaused, URI: old, Position: 100 * time.Second, Volume: -1}
	sync_(t, s2)

	if err := s2.Seek(ctx, 150*time.Second); err != nil {
		t.Fatal(err)
	}
	p2.status <- PlayerStatus{State: StatePaused, URI: old, Position: 100 * time.Second, Volume: -1}
	sync_(t, s2)
	if snap := s2.Snapshot(); snap.State != StatePaused || snap.PositionMS != 150000 {
		t.Fatalf("after the seek: %s at %d ms", snap.State, snap.PositionMS)
	}

	if err := s2.Play(ctx, nil); err != nil {
		t.Fatal(err)
	}
	loaded, _ := p2.URLs()
	p2.status <- PlayerStatus{State: StatePlaying, URI: loaded, Volume: -1}
	sync_(t, s2)
	if !strings.Contains(strings.Join(p2.Calls(), ","), "seek 150000") {
		t.Fatalf("calls = %v", p2.Calls())
	}
}

// TestResumeWaitsForPlaybackToMove replays a WiiM Pro Plus log: resuming at
// 116 s after a seek while paused, it reports 115 s twice (still rebuffering)
// before playback really moves (117 s). The bar must not run ahead and then be
// pulled back.
func TestResumeWaitsForPlaybackToMove(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "t.db"), 1)
	defer h.stop()
	p := newFake("uuid:resumemove", false)
	s := h.session(p)
	ctx := context.Background()
	if err := s.Enqueue(ctx, h.ids, ModeReplace, true, 0); err != nil {
		t.Fatal(err)
	}
	cur, _ := p.URLs()
	started(t, s, p, cur)
	p.status <- PlayerStatus{State: StatePlaying, URI: cur, Position: 170 * time.Second, Volume: -1}
	sync_(t, s)
	if err := s.Pause(ctx); err != nil {
		t.Fatal(err)
	}
	p.status <- PlayerStatus{State: StatePaused, URI: cur, Position: 170 * time.Second, Volume: -1}
	if err := s.Seek(ctx, 116007*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := s.Play(ctx, nil); err != nil {
		t.Fatal(err)
	}
	var shown []int64
	report := func(pos time.Duration, wait time.Duration) {
		p.status <- PlayerStatus{State: StatePlaying, URI: cur, Position: pos, Volume: -1}
		sync_(t, s)
		time.Sleep(wait)
		shown = append(shown, s.Snapshot().PositionMS)
	}
	report(170*time.Second, 0) // still the old position: the deferred seek is sent
	report(170*time.Second, 30*time.Millisecond)
	report(115*time.Second, 1200*time.Millisecond)
	report(115*time.Second, time.Second)
	report(117*time.Second, time.Second)
	report(118*time.Second, 0)
	for i, pos := range shown {
		if pos < 116007 || (i > 0 && pos < shown[i-1]) {
			t.Fatalf("positions shown: %v", shown)
		}
	}
	if last := shown[len(shown)-1]; last < 117900 {
		t.Fatalf("positions shown: %v", shown)
	}
}

// TestReclaimAfterSpotify replays a WiiM Pro Plus log: Spotify took over (the
// LinkPlay input mode marks the status Detached), then play was pressed in
// Brassy. The first report after the load is still Spotify's, and the input
// mode keeps saying Spotify for a while after our stream plays. The session
// must take the player back instead of detaching again.
func TestReclaimAfterSpotify(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "t.db"), 2)
	defer h.stop()
	p := newFake("uuid:reclaim", false)
	s := h.session(p)
	ctx := context.Background()
	if err := s.Enqueue(ctx, h.ids, ModeReplace, true, 0); err != nil {
		t.Fatal(err)
	}
	cur, _ := p.URLs()
	started(t, s, p, cur)
	spotify := "spotify:track:0000000000000000000000"
	p.status <- PlayerStatus{State: StatePlaying, URI: spotify, Position: 336 * time.Second, Volume: -1, Detached: true}
	sync_(t, s)
	if snap := s.Snapshot(); !snap.Detached {
		t.Fatalf("not detached when Spotify took over: %+v", snap)
	}

	if err := s.Play(ctx, nil); err != nil {
		t.Fatal(err)
	}
	loaded, _ := p.URLs()
	p.status <- PlayerStatus{State: StatePlaying, URI: spotify, Position: 353 * time.Second, Volume: -1, Detached: true}
	p.status <- PlayerStatus{State: StateStopped, URI: loaded, Position: 200 * time.Second, Volume: -1, Detached: true}
	p.status <- PlayerStatus{State: StatePlaying, URI: loaded, Volume: -1, Detached: true}
	p.status <- PlayerStatus{State: StatePlaying, URI: loaded, Position: time.Second, Volume: -1, Detached: true}
	sync_(t, s)
	if snap := s.Snapshot(); snap.Detached || snap.State != StatePlaying {
		t.Fatalf("after taking the player back: detached %v, state %s", snap.Detached, snap.State)
	}
}

// TestHandoverToSpotifyKeepsPosition replays a WiiM Pro Plus log: while Spotify
// takes over, the WiiM stops, then briefly reports our stream as playing at the
// track's full duration before Spotify's URI arrives. The detached session must
// keep the position where it stopped, not show the bar at 100 %, and play must
// resume there.
func TestHandoverToSpotifyKeepsPosition(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "t.db"), 2)
	defer h.stop()
	p := newFake("uuid:handover", false)
	s := h.session(p)
	ctx := context.Background()
	if err := s.Enqueue(ctx, h.ids, ModeReplace, true, 0); err != nil {
		t.Fatal(err)
	}
	cur, _ := p.URLs()
	started(t, s, p, cur)
	p.status <- PlayerStatus{State: StatePlaying, URI: cur, Position: 8 * time.Second, Volume: -1}
	sync_(t, s)
	p.status <- PlayerStatus{State: StateStopped, URI: cur, Position: 200 * time.Second, Volume: -1}
	p.status <- PlayerStatus{State: StatePlaying, URI: cur, Position: 200 * time.Second, Duration: 450 * time.Second, Volume: -1}
	p.status <- PlayerStatus{State: StatePlaying, URI: "spotify:track:0000000000000000000000", Volume: -1}
	sync_(t, s)
	snap := s.Snapshot()
	if !snap.Detached || snap.PositionMS < 8000 || snap.PositionMS > 9000 {
		t.Fatalf("after the handover: detached %v at %d ms, want about 8 s", snap.Detached, snap.PositionMS)
	}

	if err := s.Play(ctx, nil); err != nil {
		t.Fatal(err)
	}
	loaded, _ := p.URLs()
	p.status <- PlayerStatus{State: StatePlaying, URI: loaded, Volume: -1}
	sync_(t, s)
	if !strings.Contains(strings.Join(p.Calls(), ","), "seek 8") {
		t.Fatalf("play did not resume where it stopped: %v", p.Calls())
	}
}

// A Slimproto player keeps playing from its buffer while Brassy restarts, and then
// reports playing without a URI. The restored session continues its current entry
// at the player's position, so the rest of the track streams from the new server.
func TestRestoreContinuesPlaybackWithoutURI(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	h := newHarness(t, path, 4)
	p := newFake("slimproto:x", true)
	s := h.session(p)
	ctx := context.Background()
	if err := s.Enqueue(ctx, h.ids, ModeReplace, true, 1); err != nil {
		t.Fatal(err)
	}
	cur, _ := p.URLs()
	started(t, s, p, cur)
	h.stop()

	h2 := newHarness(t, path, 4)
	defer h2.stop()
	if err := h2.svc.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	p2 := newFake("slimproto:x", true)
	p2.startAt = true
	s2 := h2.session(p2)
	p2.status <- PlayerStatus{State: StatePlaying, Position: 42 * time.Second, Volume: -1}
	waitFor(t, "the current entry is loaded again", func() bool {
		c := p2.Calls()
		return len(c) > 0 && c[0] == "load 2 true"
	})
	p2.mu.Lock()
	at := p2.lastAt
	p2.mu.Unlock()
	if at != 42*time.Second {
		t.Errorf("continued at %v, want 42s", at)
	}
	if snap := s2.Snapshot(); snap.Index != 1 {
		t.Errorf("index %d", snap.Index)
	}
}

// A player reporting an elapsed time past the end of the current entry after a
// restart is not playing it (a WiiM idle at the end of its queue can): the entry
// is not loaded again and the session does not show it as playing.
func TestRestoreIgnoresPlayingPastTheEnd(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	h := newHarness(t, path, 4)
	p := newFake("slimproto:y", true)
	s := h.session(p)
	ctx := context.Background()
	if err := s.Enqueue(ctx, h.ids, ModeReplace, true, 3); err != nil {
		t.Fatal(err)
	}
	cur, _ := p.URLs()
	started(t, s, p, cur)
	h.stop()

	h2 := newHarness(t, path, 4)
	defer h2.stop()
	if err := h2.svc.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	p2 := newFake("slimproto:y", true)
	p2.startAt = true
	s2 := h2.session(p2)
	p2.status <- PlayerStatus{State: StatePlaying, Position: 25 * time.Minute, Volume: -1}
	sync_(t, s2)
	if c := p2.Calls(); len(c) != 0 {
		t.Errorf("player calls: %v", c)
	}
	if snap := s2.Snapshot(); snap.State == StatePlaying {
		t.Errorf("session shows %s", snap.State)
	}
}

// Previous restarts a track more than a few seconds in; pressed again soon
// after, it goes back to the previous track, however long the restart took.
func TestPreviousTwiceGoesBack(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "t.db"), 3)
	defer h.stop()
	p := newFake("uuid:prev", false)
	s := h.session(p)
	ctx := context.Background()
	if err := s.Enqueue(ctx, h.ids, ModeReplace, true, 1); err != nil {
		t.Fatal(err)
	}
	cur, _ := p.URLs()
	started(t, s, p, cur)
	p.status <- PlayerStatus{State: StatePlaying, URI: cur, Position: 10 * time.Second, Volume: -1}
	sync_(t, s)

	if err := s.Previous(ctx); err != nil {
		t.Fatal(err)
	}
	if calls := p.Calls(); calls[len(calls)-1] != "seek 0" {
		t.Fatalf("first Previous: %v", calls)
	}
	if snap := s.Snapshot(); snap.Index != 1 {
		t.Fatalf("restarting moved to index %d", snap.Index)
	}
	if err := s.Previous(ctx); err != nil {
		t.Fatal(err)
	}
	if snap := s.Snapshot(); snap.Index != 0 {
		t.Fatalf("second Previous: index %d, calls %v", snap.Index, p.Calls())
	}
}

// hide moves tracks into a switched-off music folder; their queue entries stay.
func (h *harness) hide(ids ...int64) {
	h.t.Helper()
	if _, err := h.db.W.Exec(
		`INSERT OR IGNORE INTO library_root(id, path, name, enabled) VALUES (2, '/off', 'off', 0)`,
	); err != nil {
		h.t.Fatal(err)
	}
	for _, id := range ids {
		if _, err := h.db.W.Exec(`UPDATE track SET root_id = 2 WHERE id = ?`, id); err != nil {
			h.t.Fatal(err)
		}
	}
}

func TestGaplessPreloadSkipsHiddenEntry(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "t.db"), 3)
	defer h.stop()
	h.hide(2)
	p := newFake("uuid:hidden", true)
	s := h.session(p)
	if err := s.Enqueue(context.Background(), h.ids, ModeReplace, true, 0); err != nil {
		t.Fatal(err)
	}
	cur, _ := p.URLs()
	p.status <- PlayerStatus{State: StatePlaying, URI: cur, Volume: -1}
	waitFor(t, "preload", func() bool { _, n := p.URLs(); return n != "" })
	_, next := p.URLs()
	p.status <- PlayerStatus{State: StatePlaying, URI: next, Volume: -1}
	waitFor(t, "gapless advance", func() bool { return s.Snapshot().Index == 2 })
	if got, want := fmt.Sprint(p.Calls()), "[load 1 true setnext 3]"; got != want {
		t.Errorf("calls = %v, want %v", got, want)
	}
	if ids, _, _, err := s.TrackIDs(context.Background()); err != nil || fmt.Sprint(ids) != "[1 2 3]" {
		t.Errorf("queue = %v, %v; the hidden entry should stay", ids, err)
	}
}

func TestAdvanceSkipsHiddenEntries(t *testing.T) {
	cases := []struct {
		name   string
		hidden []int64
		start  int
		repeat string
		index  int // -1: stopped
		load   string
	}{
		{"past a hidden entry", []int64{2}, 0, RepeatOff, 2, "load 3 true"},
		{"repeat-all wraps past a hidden last entry", []int64{3}, 1, RepeatAll, 0, "load 1 true"},
		{"stops when only hidden entries follow", []int64{2, 3}, 0, RepeatOff, -1, ""},
		{"repeat-one moves on from a hidden entry", []int64{1}, 0, RepeatOne, 1, "load 2 true"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, filepath.Join(t.TempDir(), "t.db"), 3)
			defer h.stop()
			p := newFake("browser:hidden", false)
			s := h.session(p)
			ctx := context.Background()
			if err := s.Enqueue(ctx, h.ids, ModeReplace, true, c.start); err != nil {
				t.Fatal(err)
			}
			if err := s.SetMode(ctx, nil, &c.repeat); err != nil {
				t.Fatal(err)
			}
			h.hide(c.hidden...)
			cur, _ := p.URLs()
			p.status <- PlayerStatus{State: StatePlaying, URI: cur, Volume: -1}
			p.status <- PlayerStatus{State: StateStopped, URI: cur, Ended: true, Volume: -1}
			sync_(t, s)
			calls := p.Calls()
			snap := s.Snapshot()
			if c.index < 0 {
				if snap.State != StateStopped || len(calls) != 1 {
					t.Errorf("state %s, calls %v; want stopped after the first load", snap.State, calls)
				}
				return
			}
			if snap.Index != c.index || calls[len(calls)-1] != c.load {
				t.Errorf("index %d, calls %v; want %d after %q", snap.Index, calls, c.index, c.load)
			}
		})
	}
}

func TestNextAndPreviousSkipHiddenEntries(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "t.db"), 3)
	defer h.stop()
	h.hide(2)
	p := newFake("uuid:skip", false)
	s := h.session(p)
	ctx := context.Background()
	if err := s.Enqueue(ctx, h.ids, ModeReplace, true, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.Next(ctx); err != nil {
		t.Fatal(err)
	}
	if snap, calls := s.Snapshot(), p.Calls(); snap.Index != 2 || calls[len(calls)-1] != "load 3 true" {
		t.Fatalf("Next: index %d, calls %v", snap.Index, calls)
	}
	if err := s.Next(ctx); !errors.Is(err, ErrBadIndex) {
		t.Errorf("Next at the end: %v", err)
	}
	if err := s.Previous(ctx); err != nil {
		t.Fatal(err)
	}
	if snap, calls := s.Snapshot(), p.Calls(); snap.Index != 0 || calls[len(calls)-1] != "load 1 true" {
		t.Fatalf("Previous: index %d, calls %v", snap.Index, calls)
	}
}

// Previous from the first playable entry, with only hidden entries before it,
// restarts it, as Previous on the first entry of a queue does.
func TestPreviousWithOnlyHiddenEntriesBefore(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "t.db"), 3)
	defer h.stop()
	h.hide(1)
	p := newFake("uuid:first", false)
	s := h.session(p)
	ctx := context.Background()
	if err := s.Enqueue(ctx, h.ids, ModeReplace, true, 1); err != nil {
		t.Fatal(err)
	}
	if err := s.Previous(ctx); err != nil {
		t.Fatal(err)
	}
	if snap, calls := s.Snapshot(), p.Calls(); snap.Index != 1 || fmt.Sprint(calls) != "[load 2 true load 2 true]" {
		t.Errorf("index %d, calls %v", snap.Index, calls)
	}
}

func TestPlaySkipsHiddenEntries(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "t.db"), 3)
	defer h.stop()
	h.hide(1)
	p := newFake("uuid:play", false)
	s := h.session(p)
	ctx := context.Background()
	if err := s.Enqueue(ctx, h.ids, ModeReplace, true, 0); err != nil {
		t.Fatal(err)
	}
	if snap, calls := s.Snapshot(), p.Calls(); snap.Index != 1 || fmt.Sprint(calls) != "[load 2 true]" {
		t.Fatalf("first play: index %d, calls %v", snap.Index, calls)
	}

	// A queue of only hidden entries does not play.
	h.hide(2, 3)
	index := 1
	if err := s.Play(ctx, &index); !errors.Is(err, library.ErrNotFound) {
		t.Errorf("play: %v", err)
	}
	if snap := s.Snapshot(); snap.State != StateStopped {
		t.Errorf("state %s, want stopped", snap.State)
	}
	if calls := p.Calls(); calls[len(calls)-1] != "stop" {
		t.Errorf("calls %v, want a stop", calls)
	}
	if err := s.Play(ctx, nil); !errors.Is(err, library.ErrNotFound) {
		t.Errorf("resume: %v", err)
	}
}

// Previous in a queue with nothing playable stops playback.
func TestPreviousWithNothingPlayableStops(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "t.db"), 2)
	defer h.stop()
	p := newFake("uuid:none", false)
	s := h.session(p)
	ctx := context.Background()
	if err := s.Enqueue(ctx, h.ids, ModeReplace, true, 1); err != nil {
		t.Fatal(err)
	}
	h.hide(1, 2)
	if err := s.Previous(ctx); !errors.Is(err, library.ErrNotFound) {
		t.Errorf("Previous: %v", err)
	}
	if snap, calls := s.Snapshot(), p.Calls(); snap.State != StateStopped || calls[len(calls)-1] != "stop" {
		t.Errorf("state %s, calls %v; want stopped", snap.State, calls)
	}
}

// Removing the playing entry succeeds when nothing left can be played; playback stops.
func TestRemoveLeavingNothingPlayableStops(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "t.db"), 3)
	defer h.stop()
	p := newFake("uuid:remove", false)
	s := h.session(p)
	ctx := context.Background()
	if err := s.Enqueue(ctx, h.ids, ModeReplace, true, 0); err != nil {
		t.Fatal(err)
	}
	h.hide(2, 3)
	if err := s.Remove(ctx, []int{0}); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if ids, _, _, err := s.TrackIDs(ctx); err != nil || fmt.Sprint(ids) != "[2 3]" {
		t.Errorf("queue = %v, %v", ids, err)
	}
	if snap, calls := s.Snapshot(), p.Calls(); snap.State != StateStopped || calls[len(calls)-1] != "stop" {
		t.Errorf("state %s, calls %v; want stopped", snap.State, calls)
	}
}

// After a restart, a player that reports playing with no URI (a Slimproto player
// whose stream was cut) is continued only if the session was playing when Brassy
// stopped: a WiiM goes silent when its stream is cut and reports playing anyway,
// also when it had been paused.
func TestContinueAfterRestartOnlyIfPlaying(t *testing.T) {
	for _, wasPlaying := range []bool{true, false} {
		t.Run(fmt.Sprintf("playing=%v", wasPlaying), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "t.db")
			ctx := context.Background()
			h := newHarness(t, path, 3)
			p := newFake("slimproto:restart", true)
			s := h.session(p)
			if err := s.Enqueue(ctx, h.ids, ModeReplace, true, 0); err != nil {
				t.Fatal(err)
			}
			cur, _ := p.URLs()
			started(t, s, p, cur)
			if !wasPlaying {
				if err := s.Pause(ctx); err != nil {
					t.Fatal(err)
				}
				p.status <- PlayerStatus{State: StatePaused, URI: cur, Position: 20 * time.Second, Volume: -1}
				sync_(t, s)
			}
			// At shutdown the player's connection closes before the session is saved.
			h.reg.Offline(p.id, p)
			waitFor(t, "the player detached", func() bool { return s.Snapshot().State != StatePlaying })
			h.stop()

			h2 := newHarness(t, path, 3)
			defer h2.stop()
			if err := h2.svc.Restore(ctx); err != nil {
				t.Fatal(err)
			}
			// Until the player is back, the session is still saved as it was.
			pending, err := h2.svc.Session("slimproto:restart")
			if err != nil {
				t.Fatal(err)
			}
			if err := pending.do(ctx, func() error { pending.persist(true); return nil }); err != nil {
				t.Fatal(err)
			}
			var saved bool
			if err := h2.db.R.QueryRow(`SELECT playing FROM session`).Scan(&saved); err != nil || saved != wasPlaying {
				t.Errorf("saved playing before the player is back: %v (%v), want %v", saved, err, wasPlaying)
			}
			p2 := newFake("slimproto:restart", true)
			p2.startAt = true
			s2 := h2.session(p2)
			p2.status <- PlayerStatus{State: StatePlaying, Position: 30 * time.Second, Volume: -1}
			sync_(t, s2)
			if wasPlaying {
				waitFor(t, "the current entry loaded", func() bool { return len(p2.Calls()) > 0 })
			} else {
				time.Sleep(100 * time.Millisecond) // a load would have been made by now
			}
			calls := p2.Calls()
			if wasPlaying && (len(calls) != 1 || calls[0] != "load 1 true") {
				t.Errorf("a playing session was not continued: %v", calls)
			}
			if !wasPlaying {
				if len(calls) != 0 {
					t.Errorf("a paused session started the player: %v", calls)
				}
				if st := s2.Snapshot().State; st != StatePaused {
					t.Errorf("state %s, want paused", st)
				}
			}
		})
	}
}

// A player that comes back reporting playback left over from before continues it only
// if the session was playing when that player went away, and only on that return. A
// WiiM's Squeezelite client reconnecting while Spotify plays on the WiiM reports
// playing too, and a start of ours would take the WiiM back from Spotify.
func TestContinueOnReturnOnlyIfPlayingWhenGone(t *testing.T) {
	for _, tc := range []struct {
		name     string
		detached bool
	}{{"playing when gone", false}, {"another input had it", true}} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, filepath.Join(t.TempDir(), "t.db"), 3)
			defer h.stop()
			ctx := context.Background()
			p := newFake("slimproto:return", true)
			s := h.session(p)
			if err := s.Enqueue(ctx, h.ids, ModeReplace, true, 0); err != nil {
				t.Fatal(err)
			}
			cur, _ := p.URLs()
			started(t, s, p, cur)
			if tc.detached {
				p.status <- PlayerStatus{State: StateStopped, Detached: true, Volume: -1}
				waitFor(t, "the session detached", func() bool { return s.Snapshot().Detached })
			}
			h.reg.Offline(p.id, p)
			waitFor(t, "the player went away", func() bool { return !s.Snapshot().Online })

			back := func() *fakePlayer {
				p2 := newFake("slimproto:return", true)
				p2.startAt = true
				h.reg.Online(ctx, p2)
				p2.status <- PlayerStatus{State: StatePlaying, Position: 30 * time.Second, Volume: -1}
				sync_(t, s)
				return p2
			}
			p2 := back()
			if tc.detached {
				time.Sleep(100 * time.Millisecond) // a load would have been made by now
				if c := p2.Calls(); len(c) != 0 {
					t.Fatalf("started the player another input had: %v", c)
				}
				return
			}
			waitFor(t, "the current entry loaded", func() bool { return len(p2.Calls()) > 0 })

			// Gone again after the user stopped it: not continued on the next return.
			if err := s.Stop(ctx); err != nil {
				t.Fatal(err)
			}
			h.reg.Offline(p2.id, p2)
			waitFor(t, "the player went away again", func() bool { return !s.Snapshot().Online })
			p3 := back()
			time.Sleep(100 * time.Millisecond)
			if c := p3.Calls(); len(c) != 0 {
				t.Errorf("continued on a later return: %v", c)
			}
		})
	}
}

// A Stop made after a player came back, but before its first report, holds: the
// leftover "playing" report that follows does not load the entry again.
func TestStopAfterReturnIsNotUndoneByLeftoverPlayback(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "t.db"), 3)
	defer h.stop()
	ctx := context.Background()
	p := newFake("slimproto:stopped", true)
	s := h.session(p)
	if err := s.Enqueue(ctx, h.ids, ModeReplace, true, 0); err != nil {
		t.Fatal(err)
	}
	cur, _ := p.URLs()
	started(t, s, p, cur)
	h.reg.Offline(p.id, p)
	waitFor(t, "the player went away", func() bool { return !s.Snapshot().Online })

	p2 := newFake("slimproto:stopped", true)
	p2.startAt = true
	h.reg.Online(ctx, p2)
	waitFor(t, "the player came back", func() bool { return s.Snapshot().Online })
	if err := s.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	p2.status <- PlayerStatus{State: StatePlaying, Position: 30 * time.Second, Volume: -1}
	sync_(t, s)
	time.Sleep(100 * time.Millisecond) // a load would have been made by now
	for _, c := range p2.Calls() {
		if c != "stop" {
			t.Fatalf("the stop was undone: %v", p2.Calls())
		}
	}
	if st := s.Snapshot().State; st != StateStopped {
		t.Errorf("state = %s, want stopped", st)
	}
}

// After a restart that continued playback, a later return of the player does not
// continue it again: the session being playing when Brassy stopped holds for the
// return after the restart only.
func TestRestartContinuesOnTheFirstReturnOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	ctx := context.Background()
	h := newHarness(t, path, 3)
	p := newFake("slimproto:again", true)
	s := h.session(p)
	if err := s.Enqueue(ctx, h.ids, ModeReplace, true, 0); err != nil {
		t.Fatal(err)
	}
	cur, _ := p.URLs()
	started(t, s, p, cur)
	h.stop()

	h2 := newHarness(t, path, 3)
	defer h2.stop()
	if err := h2.svc.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	p2 := newFake("slimproto:again", true)
	p2.startAt = true
	s2 := h2.session(p2)
	p2.status <- PlayerStatus{State: StatePlaying, Position: 10 * time.Second, Volume: -1}
	waitFor(t, "continued after the restart", func() bool { return len(p2.Calls()) > 0 })
	cur2, _ := p2.URLs()
	started(t, s2, p2, cur2)

	// Spotify takes the WiiM, whose Squeezelite client then drops off and comes back.
	p2.status <- PlayerStatus{State: StateStopped, Detached: true, Volume: -1}
	waitFor(t, "the session detached", func() bool { return s2.Snapshot().Detached })
	h2.reg.Offline(p2.id, p2)
	waitFor(t, "the player went away", func() bool { return !s2.Snapshot().Online })
	p3 := newFake("slimproto:again", true)
	p3.startAt = true
	h2.reg.Online(ctx, p3)
	p3.status <- PlayerStatus{State: StatePlaying, Position: 40 * time.Second, Volume: -1}
	sync_(t, s2)
	time.Sleep(100 * time.Millisecond)
	if c := p3.Calls(); len(c) != 0 {
		t.Errorf("continued again on a later return: %v", c)
	}
}

// block keeps the session's actor busy until the returned func is called.
func block(t *testing.T, s *Session) (release func()) {
	t.Helper()
	busy, free := make(chan struct{}), make(chan struct{})
	s.cmds <- func() { close(busy); <-free }
	<-busy
	release = sync.OnceFunc(func() { close(free) })
	t.Cleanup(release)
	return release
}

// reconnectLate replaces old with p while the session is busy, and delivers the
// notice that old went offline after the one that p came online.
func (h *harness) reconnectLate(s *Session, old, p *fakePlayer) {
	h.t.Helper()
	release := block(h.t, s)
	h.reg.mu.Lock()
	listeners := h.reg.listeners
	h.reg.listeners = nil
	h.reg.mu.Unlock()
	h.reg.Offline(old.id, old)
	h.reg.Online(context.Background(), p)
	h.reg.mu.Lock()
	h.reg.listeners = listeners
	h.reg.mu.Unlock()
	for i, notice := range []Player{p, nil} {
		for _, fn := range listeners {
			fn(p.id, notice)
		}
		waitFor(h.t, "the notice queued", func() bool { return len(s.cmds) == i+1 })
	}
	release()
	sync_(h.t, s)
}

// replace brings p online in place of the session's player, which never went offline.
func (h *harness) replace(s *Session, _, p *fakePlayer) {
	h.t.Helper()
	h.reg.Online(context.Background(), p)
	waitFor(h.t, "the player replaced", func() bool {
		var attached bool
		_ = s.do(context.Background(), func() error { attached = s.player == p; return nil })
		return attached
	})
}

func TestLateOfflineNoticeKeepsTheCurrentPlayer(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "t.db"), 1)
	defer h.stop()
	p := newFake("slimproto:late", true)
	s := h.session(p)
	p2 := newFake("slimproto:late", true)
	h.reconnectLate(s, p, p2)
	if !s.Snapshot().Online {
		t.Fatal("the session is offline though its player is back")
	}
	p2.status <- PlayerStatus{State: StateStopped, Volume: 42}
	waitFor(t, "the current player followed", func() bool { return s.Snapshot().Volume == 42 })
}

func TestQuickReconnectContinuesPlayback(t *testing.T) {
	for name, reconnect := range map[string]func(h *harness, s *Session, old, p *fakePlayer){
		"offline then online": (*harness).reconnectLate,
		"replaced":            (*harness).replace,
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, filepath.Join(t.TempDir(), "t.db"), 3)
			defer h.stop()
			p := newFake("slimproto:quick", true)
			s := h.session(p)
			if err := s.Enqueue(context.Background(), h.ids, ModeReplace, true, 1); err != nil {
				t.Fatal(err)
			}
			cur, _ := p.URLs()
			started(t, s, p, cur)

			p2 := newFake("slimproto:quick", true)
			p2.startAt = true
			reconnect(h, s, p, p2)
			p2.status <- PlayerStatus{State: StatePlaying, Position: 30 * time.Second, Volume: -1}
			waitFor(t, "the entry continued", func() bool { return len(p2.Calls()) > 0 })
			if c := p2.Calls(); c[0] != "load 2 true" || p2.lastAt != 30*time.Second {
				t.Errorf("calls = %v at %s, want load 2 at 30s", c, p2.lastAt)
			}
		})
	}
}

func TestReplacedBrowserTabPausesAtSavedPosition(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "t.db"), 1)
	defer h.stop()
	ctx := context.Background()
	p := newFake("browser:tabs", false)
	p.startAt = true
	s := h.session(p)
	if err := s.Enqueue(ctx, h.ids, ModeReplace, true, 0); err != nil {
		t.Fatal(err)
	}
	cur, _ := p.URLs()
	started(t, s, p, cur)
	p.status <- PlayerStatus{State: StatePlaying, URI: cur, Position: 40 * time.Second, Volume: -1}
	sync_(t, s)

	p2 := newFake("browser:tabs", false)
	p2.startAt = true
	h.replace(s, p, p2)
	snap := s.Snapshot()
	if !snap.Online || snap.State != StatePaused || snap.PositionMS < 40_000 || snap.PositionMS > 45_000 {
		t.Fatalf("after the replacement: online %v, %s at %d ms, want paused at about 40 s",
			snap.Online, snap.State, snap.PositionMS)
	}
	if err := s.Play(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if c := p2.Calls(); len(c) != 1 || c[0] != "load 1 true" || p2.lastAt.Milliseconds() != snap.PositionMS {
		t.Errorf("Play: calls = %v at %s, want load 1 at %d ms", c, p2.lastAt, snap.PositionMS)
	}
}

// playFrom starts the current entry at 60 s, muted, on a renderer that needs a
// seek once it plays, and returns its URL.
func playFrom(t *testing.T, h *harness, s *Session, p *fakePlayer) string {
	t.Helper()
	ctx := context.Background()
	if err := s.Enqueue(ctx, h.ids, ModeReplace, false, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.do(ctx, func() error { return s.loadFrom(0, time.Minute) }); err != nil {
		t.Fatal(err)
	}
	cur, _ := p.URLs()
	return cur
}

func countCalls(p *fakePlayer, call string) int {
	n := 0
	for _, c := range p.Calls() {
		if c == call {
			n++
		}
	}
	return n
}

func TestBlockedResumeSeekIsGivenUp(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "t.db"), 1)
	defer h.stop()
	p := newFake("uuid:blocked", false)
	p.onSeek = func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	}
	s := h.session(p)
	if err := s.do(context.Background(), func() error { s.seekLimit = 50 * time.Millisecond; return nil }); err != nil {
		t.Fatal(err)
	}
	cur := playFrom(t, h, s, p)
	p.status <- PlayerStatus{State: StatePlaying, URI: cur, Volume: -1}
	waitFor(t, "the seek", func() bool { return countCalls(p, "seek 60000") > 0 })

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Pause(ctx); err != nil {
		t.Fatalf("Pause during a blocked seek: %v", err)
	}
	if n := countCalls(p, "seek 60000"); n != 1 {
		t.Errorf("%d seeks, want 1 that uses up the limit", n)
	}
	waitFor(t, "unmute", func() bool { return countCalls(p, "mute false") == 1 })
}

func TestRefusedResumeSeekIsRetried(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "t.db"), 1)
	defer h.stop()
	p := newFake("uuid:refusing", false)
	refusals := 2
	p.onSeek = func(context.Context) error {
		if refusals > 0 {
			refusals--
			return errors.New("transition not available")
		}
		return nil
	}
	s := h.session(p)
	cur := playFrom(t, h, s, p)
	p.status <- PlayerStatus{State: StatePlaying, URI: cur, Volume: -1}
	waitFor(t, "the third seek", func() bool { return countCalls(p, "seek 60000") == 3 })
	waitFor(t, "unmute", func() bool { return countCalls(p, "mute false") == 1 })
	if snap := s.Snapshot(); snap.PositionMS != 60_000 {
		t.Errorf("position = %d ms, want 60000", snap.PositionMS)
	}
}

func TestLateUnmuteLeavesNewerStartMuted(t *testing.T) {
	h := newHarness(t, filepath.Join(t.TempDir(), "t.db"), 1)
	defer h.stop()
	p := newFake("uuid:latemute", false)
	s := h.session(p)
	cur := playFrom(t, h, s, p)
	p.status <- PlayerStatus{State: StatePlaying, URI: cur, Volume: -1}
	sync_(t, s) // the first start's unmute is now due in 0.4 s
	cur = playFrom(t, h, s, p)
	time.Sleep(600 * time.Millisecond)
	if c := p.Calls(); c[len(c)-1] == "mute false" {
		t.Fatalf("unmuted by the earlier start: %v", c)
	}
	p.status <- PlayerStatus{State: StatePlaying, URI: cur, Volume: -1}
	waitFor(t, "unmute", func() bool { c := p.Calls(); return c[len(c)-1] == "mute false" })
}
