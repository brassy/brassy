package soloist

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// fakeSoloist is a WebSocket server standing in for Soloist. It hands the test each frame it
// reads, and how the client closed the connection.
type fakeSoloist struct {
	srv    *httptest.Server
	conns  chan *websocket.Conn
	frames chan string
	closed chan websocket.StatusCode
}

func newFake(t *testing.T) *fakeSoloist {
	t.Helper()
	f := &fakeSoloist{
		conns:  make(chan *websocket.Conn, 1),
		frames: make(chan string, 64),
		closed: make(chan websocket.StatusCode, 1),
	}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Errorf("accept: %v", err)
			return
		}
		f.conns <- conn
		for {
			_, data, err := conn.Read(context.Background())
			if err != nil {
				f.closed <- websocket.CloseStatus(err)
				return
			}
			f.frames <- string(data)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeSoloist) addr() string {
	return strings.TrimPrefix(f.srv.URL, "http://")
}

func (f *fakeSoloist) conn(t *testing.T) *websocket.Conn {
	t.Helper()
	select {
	case c := <-f.conns:
		return c
	case <-time.After(5 * time.Second):
		t.Fatal("client never connected")
		return nil
	}
}

func (f *fakeSoloist) frame(t *testing.T) string {
	t.Helper()
	select {
	case s := <-f.frames:
		return s
	case <-time.After(5 * time.Second):
		t.Fatal("no frame from the client")
		return ""
	}
}

func write(t *testing.T, conn *websocket.Conn, frame string) {
	t.Helper()
	if err := conn.Write(context.Background(), websocket.MessageText, []byte(frame)); err != nil {
		t.Fatalf("write %s: %v", frame, err)
	}
}

// waitFor polls the client's snapshot until ok accepts it.
func waitFor(t *testing.T, c *Client, ok func(Snapshot) bool) Snapshot {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		s := c.Snapshot()
		if ok(s) {
			return s
		}
		if time.Now().After(deadline) {
			t.Fatalf("snapshot never matched: %+v", s)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// connect dials the fake with a clock fixed at now and drains the opening command.
func connect(t *testing.T, f *fakeSoloist, now time.Time) (*Client, *websocket.Conn, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	c, err := dial(ctx, f.addr(), func() time.Time { return now })
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	conn := f.conn(t)
	f.frame(t)
	return c, conn, cancel
}

func TestDialAsksOnlyForAuth(t *testing.T) {
	f := newFake(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if _, err := Dial(ctx, f.addr()); err != nil {
		t.Fatalf("dial: %v", err)
	}
	f.conn(t)
	if got, want := f.frame(t), `{"type":"command","command":"get_auth_state"}`; got != want {
		t.Errorf("frame = %s, want %s", got, want)
	}
	// get_state needs a sign-in, so it waits for one.
	select {
	case got := <-f.frames:
		t.Errorf("frame %s before a sign-in, want none", got)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestSignInAsksForStateAndQueue(t *testing.T) {
	f := newFake(t)
	c, conn, _ := connect(t, f, time.Now())
	write(t, conn, `{"type":"auth_state","logged_in":false,"is_active":false,"device_name":"Test speaker"}`)
	waitFor(t, c, func(s Snapshot) bool { return s.DeviceName == "Test speaker" })
	write(t, conn, `{"type":"auth_state","logged_in":true,"is_active":false,"device_name":"Test speaker"}`)
	for _, want := range []string{
		`{"type":"command","command":"get_state"}`,
		`{"type":"command","command":"get_queue","limit":10}`,
	} {
		if got := f.frame(t); got != want {
			t.Fatalf("frame = %s, want %s", got, want)
		}
	}

	// Staying signed in asks no more.
	write(t, conn, `{"type":"device_changed","logged_in":true,"is_active":true}`)
	waitFor(t, c, func(s Snapshot) bool { return s.Active })
	select {
	case got := <-f.frames:
		t.Errorf("frame %s while staying signed in, want none", got)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestQueueChangedFillsUpcoming(t *testing.T) {
	frame := func(s string) Event {
		t.Helper()
		e, err := decodeEvent([]byte(s))
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	now := time.UnixMilli(1_000_000)
	var s state
	s.apply(Event{Type: EvAuthState, LoggedIn: new(true)}, now)
	s.apply(frame(`{"type":"queue_changed",
		"previous":[{"uid":"p1","source":"context","item":{"uri":"spotify:track:0000000000000000000009"}}],
		"upcoming":[
			{"uid":"u1","source":"queue","item":{"uri":"spotify:track:0000000000000000000001","entity_type":"track",
				"decorations":{"identity":{"name":"Next Song"},"playback":{"duration_ms":180000},
					"creators":[{"entity":{"decorations":{"identity":{"name":"Artist A"}}}}]}}},
			{"uid":"u2","source":"context"},
			{"uid":"u3","source":"autoplay","item":{"uri":"spotify:episode:0000000000000000000002",
				"decorations":{"identity":{"name":"Later Episode"}}}}]}`), now)
	want := []Track{
		{
			URI:        "spotify:track:0000000000000000000001",
			Name:       "Next Song",
			Artists:    []string{"Artist A"},
			DurationMS: 180000,
			Source:     "queue",
		},
		{URI: "spotify:episode:0000000000000000000002", Name: "Later Episode", Source: "autoplay"},
	}
	if got := s.snapshot(now).Upcoming; !reflect.DeepEqual(got, want) {
		t.Fatalf("upcoming = %+v, want %+v", got, want)
	}
	wantPrev := []Track{{URI: "spotify:track:0000000000000000000009", Source: "context"}}
	if got := s.snapshot(now).Previous; !reflect.DeepEqual(got, wantPrev) {
		t.Fatalf("previous = %+v, want %+v", got, wantPrev)
	}

	// A change replaces the list; an empty one, or one without upcoming, empties it.
	s.apply(frame(`{"type":"queue_changed","previous":[],"upcoming":[
		{"uid":"u3","source":"autoplay","item":{"uri":"spotify:episode:0000000000000000000002",
			"decorations":{"identity":{"name":"Later Episode"}}}}]}`), now)
	if got := s.snapshot(now).Upcoming; !reflect.DeepEqual(got, want[1:]) {
		t.Errorf("upcoming after a change = %+v, want %+v", got, want[1:])
	}
	s.apply(frame(`{"type":"queue_changed","previous":[],"upcoming":[]}`), now)
	if got := s.snapshot(now).Upcoming; len(got) != 0 {
		t.Errorf("upcoming after an empty queue = %+v, want none", got)
	}
	s.apply(frame(`{"type":"queue_changed","upcoming":[{"item":{"uri":"spotify:track:0000000000000000000001"}}]}`), now)
	s.apply(frame(`{"type":"queue_changed","previous":[{"item":{"uri":"spotify:track:0000000000000000000001"}}]}`), now)
	if got := s.snapshot(now).Upcoming; len(got) != 0 {
		t.Errorf("upcoming after a frame without it = %+v, want none", got)
	}

	// Signing out clears it.
	s.apply(frame(`{"type":"queue_changed","upcoming":[{"item":{"uri":"spotify:track:0000000000000000000001"}}]}`), now)
	s.apply(Event{Type: EvAuthState, LoggedIn: new(false)}, now)
	if got := s.snapshot(now).Upcoming; got != nil {
		t.Errorf("upcoming after signing out = %+v, want none", got)
	}
}

func TestDialRejectsBadAddress(t *testing.T) {
	for _, addr := range []string{"", "ws://127.0.0.1:9090"} {
		if _, err := Dial(context.Background(), addr); err == nil {
			t.Errorf("Dial(%q) succeeded", addr)
		}
	}
}

func TestEventsUpdateSnapshot(t *testing.T) {
	f := newFake(t)
	now := time.UnixMilli(1_747_654_321_000)
	c, conn, _ := connect(t, f, now)

	write(t, conn, `{"type":"auth_state","logged_in":true,"is_active":false,"device_name":"Test speaker"}`)
	write(t, conn, `{"type":"playback_state","status":"paused","is_active":true,"volume":65,
		"item":{"uri":"spotify:track:t1","entity_type":"track","decorations":{
			"identity":{"name":"Song One"},
			"visual_identity":{"cover":[{"url":"https://img.invalid/s","size":"small"},{"url":"https://img.invalid/l","size":"large"}]},
			"parent":{"entity":{"uri":"spotify:album:a1","decorations":{"identity":{"name":"Album One"}}}},
			"creators":[{"entity":{"decorations":{"identity":{"name":"Artist A"}}}},{"entity":{"decorations":{"identity":{"name":"Artist B"}}}}],
			"playback":{"duration_ms":210000}}},
		"position":{"position_ms":45000,"timestamp_ms":1747654321000,"speed":0},
		"options":{"shuffle":true,"repeat":"context","playback_speed":1,"modes":{}},
		"available_actions":{"pause":{}}}`)

	want := Snapshot{
		LoggedIn:   true,
		Active:     true,
		DeviceName: "Test speaker",
		Track: &Track{
			URI:        "spotify:track:t1",
			Name:       "Song One",
			Artists:    []string{"Artist A", "Artist B"},
			Album:      "Album One",
			CoverURL:   "https://img.invalid/l",
			DurationMS: 210000,
		},
		PositionMS:    45000,
		Volume:        65,
		Shuffle:       true,
		RepeatContext: true,
	}
	got := waitFor(t, c, func(s Snapshot) bool { return s.Volume == 65 })
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("after playback_state:\n got %+v\nwant %+v", got, want)
	}

	steps := []struct {
		frame string
		check func(Snapshot) bool
	}{
		{`{"type":"playback_changed","status":"playing"}`, func(s Snapshot) bool { return s.Playing }},
		{
			`{"type":"track_changed","item":{"uri":"spotify:track:t2","decorations":{"identity":{"name":"Song Two"}}}}`,
			func(s Snapshot) bool { return s.Track != nil && s.Track.Name == "Song Two" && s.Track.Album == "" },
		},
		{`{"type":"volume_changed","volume":42}`, func(s Snapshot) bool { return s.Volume == 42 }},
		{
			`{"type":"options_changed","options":{"shuffle":false,"repeat":"track"}}`,
			func(s Snapshot) bool { return !s.Shuffle && !s.RepeatContext && s.RepeatTrack },
		},
		{
			`{"type":"position_sync","position":{"position_ms":1000,"timestamp_ms":1747654320000,"speed":1}}`,
			// One second at speed 1 since the anchor.
			func(s Snapshot) bool { return s.PositionMS == 2000 },
		},
		{
			`{"type":"device_changed","is_active":false,"device_name":"Renamed"}`,
			func(s Snapshot) bool { return !s.Active && s.DeviceName == "Renamed" && s.LoggedIn },
		},
		{`{"type":"playback_changed","status":"paused"}`, func(s Snapshot) bool { return !s.Playing }},
	}
	for _, st := range steps {
		write(t, conn, st.frame)
		waitFor(t, c, st.check)
	}
}

func TestLogoutClearsPlayback(t *testing.T) {
	f := newFake(t)
	c, conn, _ := connect(t, f, time.Now())
	write(t, conn, `{"type":"auth_state","logged_in":true,"is_active":true,"device_name":"Test speaker"}`)
	write(t, conn, `{"type":"playback_state","status":"playing","volume":30,"item":{"uri":"spotify:track:t1"}}`)
	waitFor(t, c, func(s Snapshot) bool { return s.Playing })

	write(t, conn, `{"type":"auth_state","logged_in":false,"is_active":false,"device_name":"Test speaker"}`)
	got := waitFor(t, c, func(s Snapshot) bool { return !s.LoggedIn })
	if want := (Snapshot{DeviceName: "Test speaker"}); !reflect.DeepEqual(got, want) {
		t.Fatalf("after logout: %+v, want %+v", got, want)
	}
}

func TestContextChangedSetsContext(t *testing.T) {
	f := newFake(t)
	c, conn, _ := connect(t, f, time.Now())
	write(t, conn, `{"type":"context_changed","context":{"uri":"spotify:album:0000000000000000000001",
		"decorations":{"identity":{"name":"Test Album"},
		"visual_identity":{"cover":[{"url":"https://i.scdn.co/image/small","size":"small"},{"url":"https://i.scdn.co/image/large","size":"large"}]}}}}`)
	got := waitFor(t, c, func(s Snapshot) bool { return s.Context != nil })
	want := &Context{
		URI:      "spotify:album:0000000000000000000001",
		Name:     "Test Album",
		CoverURL: "https://i.scdn.co/image/large",
	}
	if !reflect.DeepEqual(got.Context, want) {
		t.Fatalf("context = %+v, want %+v", got.Context, want)
	}

	// A context without decorations keeps its URI only.
	write(t, conn, `{"type":"context_changed","context":{"uri":"spotify:playlist:0000000000000000000002"}}`)
	got = waitFor(t, c, func(s Snapshot) bool { return s.Context != nil && s.Context.URI != want.URI })
	if want := (&Context{URI: "spotify:playlist:0000000000000000000002"}); !reflect.DeepEqual(got.Context, want) {
		t.Fatalf("context = %+v, want %+v", got.Context, want)
	}

	// A sign-out clears it.
	write(t, conn, `{"type":"auth_state","logged_in":true,"is_active":true}`)
	waitFor(t, c, func(s Snapshot) bool { return s.LoggedIn })
	write(t, conn, `{"type":"auth_state","logged_in":false}`)
	got = waitFor(t, c, func(s Snapshot) bool { return !s.LoggedIn })
	if got.Context != nil {
		t.Fatalf("context after logout = %+v, want nil", got.Context)
	}
}

func TestPlaybackStateCarriesContext(t *testing.T) {
	f := newFake(t)
	c, conn, _ := connect(t, f, time.Now())
	write(
		t,
		conn,
		`{"type":"playback_state","status":"playing","item":{"uri":"spotify:track:t1"},"context":{"uri":"spotify:album:0000000000000000000001"}}`,
	)
	got := waitFor(t, c, func(s Snapshot) bool { return s.Context != nil })
	if got.Context.URI != "spotify:album:0000000000000000000001" {
		t.Fatalf("context = %+v", got.Context)
	}
	// Nothing loaded: the context goes with the track.
	write(t, conn, `{"type":"playback_state","status":"paused"}`)
	got = waitFor(t, c, func(s Snapshot) bool { return s.Track == nil })
	if got.Context != nil {
		t.Fatalf("context with nothing loaded = %+v, want nil", got.Context)
	}
}

func TestUnknownFramesAreIgnored(t *testing.T) {
	f := newFake(t)
	c, conn, _ := connect(t, f, time.Now())
	for _, frame := range []string{
		`not json`,
		`{"no":"type"}`,
		`{"type":"something_new","volume":99}`,
		`{"type":"command_result","command":"pause"}`,
		`{"type":"error","message":"command requires authentication"}`,
		`{"type":"volume_changed","volume":7}`,
	} {
		write(t, conn, frame)
	}
	got := waitFor(t, c, func(s Snapshot) bool { return s.Volume == 7 })
	if want := (Snapshot{Volume: 7}); !reflect.DeepEqual(got, want) {
		t.Fatalf("snapshot = %+v, want %+v", got, want)
	}
	select {
	case <-c.Done():
		t.Fatalf("connection closed: %v", c.Err())
	default:
	}
}

func TestSendEncoding(t *testing.T) {
	f := newFake(t)
	c, _, _ := connect(t, f, time.Now())
	cases := []struct {
		cmd  Command
		want string
	}{
		{Command{Name: CmdPause}, `{"type":"command","command":"pause"}`},
		{
			Command{Name: CmdPlay, URI: "spotify:playlist:p1"},
			`{"type":"command","command":"play","uri":"spotify:playlist:p1"}`,
		},
		{
			Command{Name: CmdSeek, PositionMS: new(int64(30000))},
			`{"type":"command","command":"seek","position_ms":30000}`,
		},
		{Command{Name: CmdSetVolume, Volume: new(0)}, `{"type":"command","command":"set_volume","volume":0}`},
		{
			Command{Name: CmdSetShuffle, Enabled: new(false)},
			`{"type":"command","command":"set_shuffle","enabled":false}`,
		},
		{Command{Name: CmdGetQueue, Limit: new(10)}, `{"type":"command","command":"get_queue","limit":10}`},
	}
	for _, tc := range cases {
		if err := c.Send(context.Background(), tc.cmd); err != nil {
			t.Fatalf("send %s: %v", tc.cmd.Name, err)
		}
		if got := f.frame(t); got != tc.want {
			t.Errorf("frame = %s, want %s", got, tc.want)
		}
	}
	if err := c.Send(context.Background(), Command{}); err == nil {
		t.Error("Send of a command without a name succeeded")
	}
}

func TestCancelClosesCleanly(t *testing.T) {
	f := newFake(t)
	c, _, cancel := connect(t, f, time.Now())
	cancel()
	select {
	case <-c.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("connection still open after cancel")
	}
	if err := c.Err(); err != nil {
		t.Errorf("Err = %v, want nil", err)
	}
	select {
	case code := <-f.closed:
		if code != websocket.StatusNormalClosure {
			t.Errorf("close status = %v, want normal closure", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server never saw the close")
	}
}

func TestServerCloseReportsError(t *testing.T) {
	f := newFake(t)
	c, conn, _ := connect(t, f, time.Now())
	_ = conn.Close(websocket.StatusGoingAway, "")
	select {
	case <-c.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("client did not notice the close")
	}
	if c.Err() == nil {
		t.Error("Err = nil after Soloist closed the connection")
	}
}

func TestSnapshotPosition(t *testing.T) {
	anchor := time.UnixMilli(1_000_000)
	var s state
	s.apply(Event{Type: EvTrackChanged, Item: &Entity{
		URI:         "spotify:track:t1",
		Decorations: Decorations{Playback: Playback{DurationMS: 10_000}},
	}}, anchor)
	s.apply(
		Event{Type: EvPositionSync, Position: &Position{PositionMS: 4000, TimestampMS: 1_000_000, Speed: 1}},
		anchor,
	)

	if got := s.snapshot(anchor.Add(3 * time.Second)).PositionMS; got != 7000 {
		t.Errorf("position after 3 s = %d, want 7000", got)
	}
	if got := s.snapshot(anchor.Add(time.Minute)).PositionMS; got != 10_000 {
		t.Errorf("position past the end = %d, want the duration", got)
	}

	// Without a timestamp, the anchor is when the event arrived.
	s.apply(Event{Type: EvPositionSync, Position: &Position{PositionMS: 500, Speed: 0}}, anchor)
	if got := s.snapshot(anchor.Add(time.Minute)).PositionMS; got != 500 {
		t.Errorf("paused position = %d, want 500", got)
	}
}

func TestCommandWithoutNameDoesNotEncode(t *testing.T) {
	if _, err := json.Marshal(Command{}); err == nil {
		t.Error("marshal of a command without a name succeeded")
	}
}

func TestPauseStopsPosition(t *testing.T) {
	anchor := time.UnixMilli(1_000_000)
	var s state
	s.apply(
		Event{Type: EvPositionSync, Position: &Position{PositionMS: 1000, TimestampMS: 1_000_000, Speed: 1}},
		anchor,
	)
	s.apply(Event{Type: EvPlaybackChanged, Status: "paused"}, anchor.Add(2*time.Second))
	if got := s.snapshot(anchor.Add(time.Minute)).PositionMS; got != 3000 {
		t.Errorf("position a minute after pausing = %d, want 3000", got)
	}
}

func TestTrackChange(t *testing.T) {
	anchor := time.UnixMilli(1_000_000)
	track := func(uri string) *Entity {
		return &Entity{URI: uri, Decorations: Decorations{Playback: Playback{DurationMS: 100_000}}}
	}
	var s state
	s.apply(Event{Type: EvTrackChanged, Item: track("spotify:track:t1")}, anchor)
	s.apply(
		Event{Type: EvPositionSync, Position: &Position{PositionMS: 50_000, TimestampMS: 1_000_000, Speed: 1}},
		anchor,
	)

	// The same track again keeps the position.
	s.apply(Event{Type: EvTrackChanged, Item: track("spotify:track:t1")}, anchor.Add(time.Second))
	if got := s.snapshot(anchor.Add(time.Second)).PositionMS; got != 51_000 {
		t.Errorf("position after the same track = %d, want 51000", got)
	}

	// A new track starts from 0 and keeps playing.
	s.apply(Event{Type: EvTrackChanged, Item: track("spotify:track:t2")}, anchor.Add(time.Second))
	if got := s.snapshot(anchor.Add(3 * time.Second)).PositionMS; got != 2000 {
		t.Errorf("position 2 s into the new track = %d, want 2000", got)
	}

	// A track_changed without an item keeps the track.
	s.apply(Event{Type: EvTrackChanged}, anchor.Add(3*time.Second))
	if got := s.snapshot(anchor).Track; got == nil || got.URI != "spotify:track:t2" {
		t.Errorf("track after an empty track_changed = %+v, want t2", got)
	}

	// A playback_state without an item means nothing is loaded.
	s.apply(Event{Type: EvPlaybackState, Status: "idle"}, anchor.Add(3*time.Second))
	if got := s.snapshot(anchor).Track; got != nil {
		t.Errorf("track after a playback_state without an item = %+v, want nil", got)
	}
}

func TestPlaybackStateWithNewItemResetsPosition(t *testing.T) {
	anchor := time.UnixMilli(1_000_000)
	var s state
	s.apply(Event{Type: EvTrackChanged, Item: &Entity{
		URI:         "spotify:track:t1",
		Decorations: Decorations{Playback: Playback{DurationMS: 10_000}},
	}}, anchor)
	s.apply(
		Event{Type: EvPositionSync, Position: &Position{PositionMS: 9000, TimestampMS: 1_000_000, Speed: 1}},
		anchor,
	)

	// A full snapshot with a new, longer item and no position.
	s.apply(Event{Type: EvPlaybackState, Status: "paused", Item: &Entity{
		URI:         "spotify:track:t2",
		Decorations: Decorations{Playback: Playback{DurationMS: 100_000}},
	}}, anchor.Add(5*time.Second))
	if got := s.snapshot(anchor.Add(time.Minute)).PositionMS; got != 0 {
		t.Errorf("position on the new item = %d, want 0", got)
	}
}

func TestContextChangeDropsTheOldQueue(t *testing.T) {
	now := time.UnixMilli(1_000_000)
	var s state
	s.apply(Event{Type: EvAuthState, LoggedIn: new(true)}, now)
	frame := func(js string) Event {
		t.Helper()
		e, err := decodeEvent([]byte(js))
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	s.apply(frame(`{"type":"context_changed","context":{"uri":"spotify:album:0000000000000000000001"}}`), now)
	s.apply(frame(`{"type":"queue_changed",
		"previous":[{"source":"context","item":{"uri":"spotify:track:0000000000000000000009"}}],
		"upcoming":[{"source":"context","item":{"uri":"spotify:track:0000000000000000000001"}}]}`), now)
	// The same context again keeps the queue.
	s.apply(frame(`{"type":"context_changed","context":{"uri":"spotify:album:0000000000000000000001"}}`), now)
	if got := s.snapshot(now); len(got.Upcoming) != 1 || len(got.Previous) != 1 {
		t.Fatalf("queue = %+v / %+v, want kept for the same context", got.Previous, got.Upcoming)
	}
	s.apply(frame(`{"type":"context_changed","context":{"uri":"spotify:album:0000000000000000000002"}}`), now)
	if got := s.snapshot(now); len(got.Upcoming) != 0 || len(got.Previous) != 0 {
		t.Fatalf("queue = %+v / %+v, want dropped for another context", got.Previous, got.Upcoming)
	}
}
