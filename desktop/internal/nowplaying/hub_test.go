package nowplaying

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"
)

// event is one call to fakeNative: "set", "art", "clear" or "close".
type event struct {
	kind string
	info Info
	img  []byte
}

type fakeNative struct {
	mu     sync.Mutex
	events []event
}

func (f *fakeNative) add(e event) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, e)
}

func (f *fakeNative) Set(i Info)        { f.add(event{kind: "set", info: i}) }
func (f *fakeNative) SetArt(img []byte) { f.add(event{kind: "art", img: img}) }
func (f *fakeNative) Clear()            { f.add(event{kind: "clear"}) }
func (f *fakeNative) Close()            { f.add(event{kind: "close"}) }

func (f *fakeNative) of(kind string) []event {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []event
	for _, e := range f.events {
		if e.kind == kind {
			out = append(out, e)
		}
	}
	return out
}

// waitFor waits until there are n events of kind.
func (f *fakeNative) waitFor(t *testing.T, kind string, n int) []event {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if got := f.of(kind); len(got) >= n {
			return got
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %d %q events; have %d", n, kind, len(f.of(kind)))
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func newHub(artBase string) (*Hub, *fakeNative) {
	f := &fakeNative{}
	h := New(func(func(Command) bool) Native { return f }, artBase)
	return h, f
}

// attached returns a client that h takes as the current page.
func attached(t *testing.T, h *Hub) *client {
	t.Helper()
	c := &client{cmds: make(chan Command, cmdBuffer), kick: make(chan struct{})}
	if !h.attach(c) {
		t.Fatal("attach refused")
	}
	return c
}

func stateJSON(t *testing.T, fields map[string]any) []byte {
	t.Helper()
	m := map[string]any{"type": "state", "title": "Song", "artist": "Artist", "album": "Album"}
	maps.Copy(m, fields)
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func dial(t *testing.T, srv *httptest.Server) *websocket.Conn {
	t.Helper()
	conn, resp, err := websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	return conn
}

// timeout bounds a read, so that a socket that stays open fails the test rather than hanging it.
func timeout(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func write(t *testing.T, conn *websocket.Conn, b []byte) {
	t.Helper()
	if err := conn.Write(t.Context(), websocket.MessageText, b); err != nil {
		t.Fatal(err)
	}
}

func TestStateElapsedAddsTransit(t *testing.T) {
	h, f := newHub("")
	now := time.UnixMilli(1_000_000)
	h.now = func() time.Time { return now }
	c := attached(t, h)

	h.receive(c, stateJSON(t, map[string]any{
		"durationMs": 200_000, "positionMs": 10_000, "sentAt": now.UnixMilli() - 1000, "playing": true,
		"canSeek": true,
	}))
	h.receive(c, stateJSON(t, map[string]any{
		"durationMs": 200_000, "positionMs": 10_000, "sentAt": now.UnixMilli() - 1000, "playing": false,
	}))

	sets := f.of("set")
	want := Info{
		Title: "Song", Artist: "Artist", Album: "Album",
		Duration: 200 * time.Second, Elapsed: 11 * time.Second, Playing: true, CanSeek: true,
	}
	if len(sets) != 2 || sets[0].info != want {
		t.Fatalf("sets = %+v, want first %+v", sets, want)
	}
	if got := sets[1].info.Elapsed; got != 10*time.Second {
		t.Errorf("paused elapsed = %v, want 10s: no transit while paused", got)
	}
}

func TestStateElapsedBounds(t *testing.T) {
	now := time.UnixMilli(1_000_000)
	for _, tc := range []struct {
		name               string
		sentAt, durationMs int64
		want               time.Duration
	}{
		{"sent in the future", now.UnixMilli() + 3000, 200_000, 10 * time.Second},
		{"transit over the cap", now.UnixMilli() - 60_000, 200_000, 10*time.Second + maxTransit},
		{"past the end", now.UnixMilli() - 3000, 12_000, 12 * time.Second},
		{"unknown duration", now.UnixMilli() - 3000, 0, 13 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, f := newHub("")
			h.now = func() time.Time { return now }
			h.receive(attached(t, h), stateJSON(t, map[string]any{
				"durationMs": tc.durationMs, "positionMs": 10_000, "sentAt": tc.sentAt, "playing": true,
			}))
			if got := f.of("set")[0].info.Elapsed; got != tc.want {
				t.Errorf("elapsed = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestNullTitleClears(t *testing.T) {
	h, f := newHub("")
	c := attached(t, h)
	h.receive(c, stateJSON(t, nil))
	h.receive(c, stateJSON(t, map[string]any{"title": nil}))
	if len(f.of("set")) != 1 || len(f.of("clear")) != 1 {
		t.Fatalf("events = %+v, want one set then one clear", f.events)
	}
}

func TestMalformedRefused(t *testing.T) {
	for name, msg := range map[string]string{
		"not json":      `{"type":`,
		"unknown field": `{"type":"state","title":"x","volume":3}`,
		"other type":    `{"type":"hello","title":"x"}`,
		"wrong type":    `{"type":"state","title":3}`,
		"negative":      `{"type":"state","title":"x","positionMs":-1}`,
		"art both":      `{"type":"state","title":"x","art":{"brassyId":1,"spotifyUrl":"https://i.scdn.co/a"}}`,
		"art neither":   `{"type":"state","title":"x","art":{}}`,
		"two values":    `{"type":"state","title":"x"} {}`,
		"no title":      `{"type":"state","artist":"x"}`,
	} {
		t.Run(name, func(t *testing.T) {
			h, f := newHub("")
			h.receive(attached(t, h), []byte(msg))
			if len(f.events) != 0 {
				t.Errorf("events = %+v, want none", f.events)
			}
		})
	}
}

func TestStaleClientIgnored(t *testing.T) {
	h, f := newHub("")
	old := attached(t, h)
	attached(t, h)
	select {
	case <-old.kick:
	default:
		t.Fatal("old client not kicked")
	}
	if old.code != StatusReplaced {
		t.Errorf("code = %v, want %v", old.code, StatusReplaced)
	}
	h.receive(old, stateJSON(t, nil))
	h.detach(old)
	if len(f.events) != 0 {
		t.Errorf("events = %+v, want none from a replaced page", f.events)
	}
}

func TestSocketStateAndDisconnect(t *testing.T) {
	h, f := newHub("")
	srv := httptest.NewServer(h)
	defer srv.Close()

	conn := dial(t, srv)
	write(t, conn, stateJSON(t, nil))
	if got := f.waitFor(t, "set", 1)[0].info.Title; got != "Song" {
		t.Errorf("title = %q", got)
	}
	_ = conn.Close(websocket.StatusNormalClosure, "")
	f.waitFor(t, "clear", 1)
}

func TestSocketReplaced(t *testing.T) {
	h, f := newHub("")
	srv := httptest.NewServer(h)
	defer srv.Close()

	first := dial(t, srv)
	write(t, first, stateJSON(t, nil))
	f.waitFor(t, "set", 1)

	second := dial(t, srv)
	_, _, err := first.Read(timeout(t))
	if got := websocket.CloseStatus(err); got != StatusReplaced {
		t.Fatalf("first closed with %v (%v), want %v", got, err, StatusReplaced)
	}
	write(t, second, stateJSON(t, map[string]any{"title": "Next"}))
	if got := f.waitFor(t, "set", 2)[1].info.Title; got != "Next" {
		t.Errorf("title = %q, want Next", got)
	}
	if n := len(f.of("clear")); n != 0 {
		t.Errorf("%d clears, want none: the replaced page's close isn't the page going", n)
	}
}

func TestCommand(t *testing.T) {
	h, f := newHub("")
	if h.Command(Command{Cmd: CmdToggle}) {
		t.Error("Command with no page = true")
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	conn := dial(t, srv)
	write(t, conn, stateJSON(t, nil))
	f.waitFor(t, "set", 1) // attached by now

	for _, tc := range []struct {
		cmd  Command
		want string
	}{
		{Command{Cmd: CmdToggle}, `{"cmd":"toggle"}`},
		{Command{Cmd: CmdSeek, Position: 1500 * time.Millisecond}, `{"cmd":"seek","positionMs":1500}`},
		{Command{Cmd: CmdSeek}, `{"cmd":"seek","positionMs":0}`},
		{Command{Cmd: CmdOpen, Page: "settings"}, `{"cmd":"open","page":"settings"}`},
	} {
		if !h.Command(tc.cmd) {
			t.Fatalf("Command(%+v) = false", tc.cmd)
		}
		_, b, err := conn.Read(timeout(t))
		if err != nil {
			t.Fatal(err)
		}
		if string(b) != tc.want {
			t.Errorf("got %s, want %s", b, tc.want)
		}
	}
}

func TestCommandFullBufferDrops(t *testing.T) {
	h, _ := newHub("")
	attached(t, h)
	for range cmdBuffer {
		if !h.Command(Command{Cmd: CmdNext}) {
			t.Fatal("Command dropped before the buffer is full")
		}
	}
	if h.Command(Command{Cmd: CmdNext}) {
		t.Error("Command with a full buffer = true")
	}
}

func TestClose(t *testing.T) {
	h, f := newHub("")
	srv := httptest.NewServer(h)
	defer srv.Close()
	conn := dial(t, srv)
	write(t, conn, stateJSON(t, nil))
	f.waitFor(t, "set", 1)

	h.Close()
	if len(f.of("close")) != 1 {
		t.Fatal("Close didn't close the native before returning")
	}
	if h.Command(Command{Cmd: CmdToggle}) {
		t.Error("Command after Close = true")
	}
	_, _, err := conn.Read(timeout(t))
	if got := websocket.CloseStatus(err); got != websocket.StatusGoingAway {
		t.Errorf("page closed with %v (%v), want going away", got, err)
	}
	again := dial(t, srv)
	_, _, err = again.Read(timeout(t))
	if got := websocket.CloseStatus(err); got != websocket.StatusGoingAway {
		t.Errorf("new page closed with %v (%v), want going away", got, err)
	}
	if n := len(f.of("set")) + len(f.of("clear")); n != 1 {
		t.Errorf("%d set and clear calls, want the one set before Close", n)
	}
}

func TestBrassyArtFetchedFromLoopback(t *testing.T) {
	var hits atomic.Int32
	art := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path != "/art/7" || r.URL.RawQuery != "size=600" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte("image 7"))
	}))
	defer art.Close()
	h, f := newHub(art.URL)
	c := attached(t, h)

	h.receive(c, stateJSON(t, map[string]any{"art": map[string]any{"brassyId": 7}}))
	arts := f.waitFor(t, "art", 2)
	if arts[0].img != nil || string(arts[1].img) != "image 7" {
		t.Fatalf("art = %q, %q; want nil then the image", arts[0].img, arts[1].img)
	}
	// The same art again, as on a pause or a new track of the same album, isn't fetched again.
	h.receive(c, stateJSON(t, map[string]any{"title": "Other", "art": map[string]any{"brassyId": 7}}))
	if hits.Load() != 1 || len(f.of("art")) != 2 {
		t.Errorf("hits = %d, art events = %d; want 1 and 2", hits.Load(), len(f.of("art")))
	}
	// After a clear, as on a page reload, the last image is set from the cache.
	h.receive(c, stateJSON(t, map[string]any{"title": nil}))
	h.receive(c, stateJSON(t, map[string]any{"art": map[string]any{"brassyId": 7}}))
	arts = f.of("art")
	if hits.Load() != 1 || len(arts) != 3 || string(arts[2].img) != "image 7" {
		t.Errorf("hits = %d, art = %+v; want the cached image without a fetch", hits.Load(), arts)
	}
}

// fakeArt serves art in-process. A URL in block waits until its channel is closed or, unless
// deaf, the request is cancelled; a URL in redirect answers 302 to its value.
type fakeArt struct {
	mu        sync.Mutex
	urls      []string
	cancelled []string
	block     map[string]chan struct{}
	deaf      bool
	body      map[string][]byte
	redirect  map[string]string
}

func (a *fakeArt) RoundTrip(r *http.Request) (*http.Response, error) {
	u := r.URL.String()
	a.mu.Lock()
	a.urls = append(a.urls, u)
	ch, body, to := a.block[u], a.body[u], a.redirect[u]
	a.mu.Unlock()
	done := r.Context().Done()
	if a.deaf {
		done = nil
	}
	if ch != nil {
		select {
		case <-ch:
		case <-done:
			a.mu.Lock()
			a.cancelled = append(a.cancelled, u)
			a.mu.Unlock()
			return nil, r.Context().Err()
		}
	}
	if to != "" {
		return &http.Response{
			StatusCode: http.StatusFound, Body: http.NoBody, Request: r, Header: http.Header{"Location": {to}},
		}, nil
	}
	return &http.Response{
		StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(body)), Request: r, Header: http.Header{},
	}, nil
}

func (a *fakeArt) fetched() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.urls...)
}

func (a *fakeArt) wereCancelled() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.cancelled...)
}

func artHub(a *fakeArt) (*Hub, *fakeNative) {
	h, f := newHub("http://127.0.0.1:47800")
	h.client.Transport = a
	return h, f
}

func TestSpotifyArtHosts(t *testing.T) {
	for _, tc := range []struct {
		url   string
		fetch bool
	}{
		{"https://i.scdn.co/image/abc", true},
		{"https://mosaic.scdn.co/640/abc", true},
		{"http://i.scdn.co/image/abc", false},
		{"https://i.scdn.co:8443/image/abc", false},
		{"https://user@i.scdn.co/image/abc", false},
		{"https://example.com/image/abc", false},
		{"https://i.scdn.co.example.com/image/abc", false},
		{"http://127.0.0.1:47800/art/1", false},
	} {
		t.Run(tc.url, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a := &fakeArt{body: map[string][]byte{tc.url: []byte("img")}}
				h, f := artHub(a)
				h.receive(attached(t, h), stateJSON(t, map[string]any{"art": map[string]any{"spotifyUrl": tc.url}}))
				synctest.Wait()

				if len(f.of("set")) != 1 {
					t.Error("text not set")
				}
				fetched := len(a.fetched()) == 1
				if fetched != tc.fetch {
					t.Errorf("fetched = %v, want %v", a.fetched(), tc.fetch)
				}
				if arts := f.of("art"); tc.fetch != (len(arts) == 2 && string(arts[1].img) == "img") {
					t.Errorf("art events = %+v", arts)
				}
			})
		})
	}
}

func TestLateArtDropped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const one, two = "http://127.0.0.1:47800/art/1?size=600", "http://127.0.0.1:47800/art/2?size=600"
		release := make(chan struct{})
		// The fetch of one finishes after the art changed, as if it missed the cancel.
		a := &fakeArt{
			deaf:  true,
			block: map[string]chan struct{}{one: release},
			body:  map[string][]byte{one: []byte("one"), two: []byte("two")},
		}
		h, f := artHub(a)
		c := attached(t, h)

		h.receive(c, stateJSON(t, map[string]any{"art": map[string]any{"brassyId": 1}}))
		synctest.Wait()
		h.receive(c, stateJSON(t, map[string]any{"title": "Next", "art": map[string]any{"brassyId": 2}}))
		synctest.Wait()
		close(release)
		synctest.Wait()

		arts := f.of("art")
		got := make([]string, 0, len(arts))
		for _, e := range arts {
			got = append(got, string(e.img))
		}
		if strings.Join(got, ",") != ",,two" {
			t.Errorf("art = %q, want cleared twice then two only", got)
		}
	})
}

func TestArtTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const u = "http://127.0.0.1:47800/art/1?size=600"
		a := &fakeArt{block: map[string]chan struct{}{u: make(chan struct{})}}
		h, _ := artHub(a)
		start := time.Now()
		_, err := h.fetch(t.Context(), u)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want a timeout", err)
		}
		if d := time.Since(start); d != artTimeout {
			t.Errorf("gave up after %v, want %v", d, artTimeout)
		}
	})
}

func TestArtSizeCap(t *testing.T) {
	const u = "http://127.0.0.1:47800/art/1?size=600"
	for _, tc := range []struct {
		size int
		ok   bool
	}{{artMaxSize, true}, {artMaxSize + 1, false}} {
		a := &fakeArt{body: map[string][]byte{u: make([]byte, tc.size)}}
		h, _ := artHub(a)
		img, err := h.fetch(t.Context(), u)
		if (err == nil) != tc.ok || tc.ok && len(img) != tc.size {
			t.Errorf("size %d: len %d, err %v; want ok = %v", tc.size, len(img), err, tc.ok)
		}
	}
}

func TestArtChangeCancelsFetch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const one, two = "http://127.0.0.1:47800/art/1?size=600", "http://127.0.0.1:47800/art/2?size=600"
		a := &fakeArt{block: map[string]chan struct{}{one: make(chan struct{}), two: make(chan struct{})}}
		h, _ := artHub(a)
		c := attached(t, h)

		h.receive(c, stateJSON(t, map[string]any{"art": map[string]any{"brassyId": 1}}))
		h.receive(c, stateJSON(t, map[string]any{"art": map[string]any{"brassyId": 2}}))
		synctest.Wait()
		if got := a.wereCancelled(); len(got) != 1 || got[0] != one {
			t.Errorf("cancelled = %q after the art changed, want %q", got, one)
		}
		h.Close()
		synctest.Wait()
		if got := a.wereCancelled(); len(got) != 2 || got[1] != two {
			t.Errorf("cancelled = %q after Close, want %q too", got, two)
		}
	})
}

func TestArtRedirects(t *testing.T) {
	for _, tc := range []struct {
		to   string
		want string
	}{
		{"https://mosaic.scdn.co/640/abc", "img"},
		{"https://example.com/abc", ""},
		{"http://127.0.0.1:47800/art/1?size=600", ""},
	} {
		t.Run(tc.to, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const from = "https://i.scdn.co/image/abc"
				a := &fakeArt{redirect: map[string]string{from: tc.to}, body: map[string][]byte{tc.to: []byte("img")}}
				h, f := artHub(a)
				h.receive(attached(t, h), stateJSON(t, map[string]any{"art": map[string]any{"spotifyUrl": from}}))
				synctest.Wait()

				arts := f.of("art")
				if got := string(arts[len(arts)-1].img); got != tc.want {
					t.Errorf("art = %q, want %q", got, tc.want)
				}
				if fetched := a.fetched(); tc.want == "" && len(fetched) != 1 {
					t.Errorf("fetched %q, want the first URL only", fetched)
				}
			})
		})
	}
}

func TestArtRedirectLimit(t *testing.T) {
	for _, tc := range []struct {
		hops int
		want string
	}{{maxRedirects, "img"}, {maxRedirects + 1, ""}} {
		synctest.Test(t, func(t *testing.T) {
			a := &fakeArt{redirect: map[string]string{}, body: map[string][]byte{}}
			url := func(i int) string { return "https://i.scdn.co/image/" + strconv.Itoa(i) }
			for i := range tc.hops {
				a.redirect[url(i)] = url(i + 1)
			}
			a.body[url(tc.hops)] = []byte("img")
			h, f := artHub(a)
			h.receive(attached(t, h), stateJSON(t, map[string]any{"art": map[string]any{"spotifyUrl": url(0)}}))
			synctest.Wait()

			arts := f.of("art")
			if got := string(arts[len(arts)-1].img); got != tc.want {
				t.Errorf("%d redirects: art = %q, want %q", tc.hops, got, tc.want)
			}
		})
	}
}
