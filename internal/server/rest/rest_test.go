package rest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/rs/zerolog"

	"github.com/brassy/brassy/internal/artwork"
	"github.com/brassy/brassy/internal/auth"
	"github.com/brassy/brassy/internal/config"
	"github.com/brassy/brassy/internal/events"
	"github.com/brassy/brassy/internal/library"
	"github.com/brassy/brassy/internal/listenbrainz"
	"github.com/brassy/brassy/internal/netutil"
	"github.com/brassy/brassy/internal/playback"
	"github.com/brassy/brassy/internal/scanner"
	"github.com/brassy/brassy/internal/store"
)

type testServer struct {
	*httptest.Server
	api *API
	db  *store.DB
	// au is set when logins are on; bearer is then an admin's API token that do sends.
	au     *Auth
	bearer string
}

// forAuthModes runs fn against a server with logins off and one with logins on, where the test
// acts as an admin with an API token.
func forAuthModes(t *testing.T, fn func(t *testing.T, s *testServer)) {
	t.Helper()
	t.Run("auth=off", func(t *testing.T) { fn(t, newTestServer(t)) })
	t.Run("auth=on", func(t *testing.T) {
		s := newTestServerAuth(t)
		ctx := context.Background()
		u, err := s.au.Service.CreateUser(ctx, "admin", "correct horse battery", true)
		if err != nil {
			t.Fatal(err)
		}
		if s.bearer, _, err = s.au.Service.CreateToken(ctx, u.ID, "tests"); err != nil {
			t.Fatal(err)
		}
		fn(t, s)
	})
}

// header returns the headers every test request carries: the API token when logins are on.
func (s *testServer) header() http.Header {
	h := http.Header{}
	if s.bearer != "" {
		h.Set("Authorization", "Bearer "+s.bearer)
	}
	return h
}

func newTestServer(t *testing.T) *testServer {
	t.Helper()
	return newServer(t, false)
}

// newTestServerAuth returns a server with logins on and no accounts yet.
func newTestServerAuth(t *testing.T) *testServer {
	t.Helper()
	return newServer(t, true)
}

func newServer(t *testing.T, withAuth bool) *testServer {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	dir := t.TempDir()
	db, err := store.Open(ctx, filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		if _, err := db.W.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO library_root(id, path, name) VALUES (1, ?, 'music')`, dir)
	exec(`INSERT INTO artist(id, name, sort_name, name_key) VALUES (1, 'The Testers', 'Testers, The', 'the testers')`)
	exec(`INSERT INTO genre(id, name) VALUES (1, 'Rock')`)
	for a := 1; a <= 2; a++ {
		exec(`INSERT INTO album(id, title, sort_title, album_artist, year, group_key, track_count, added_at, updated_at)
			VALUES (?, ?, ?, 'The Testers', ?, ?, 3, ?, 0)`, a, fmt.Sprintf("Album %d", a), fmt.Sprintf("Album %d", a), 2000+a, fmt.Sprint(a), a)
		exec(`INSERT INTO album_artist(album_id, artist_id, position) VALUES (?, 1, 0)`, a)
		exec(
			`INSERT INTO album_fts(rowid, title, album_artist) VALUES (?, ?, 'The Testers')`,
			a,
			fmt.Sprintf("Album %d", a),
		)
		for tr := 1; tr <= 3; tr++ {
			id := a*10 + tr
			exec(`INSERT INTO track(id, root_id, path, rel_dir, size, mtime, album_id, title, artist, track_no, disc_no,
				duration_ms, codec, container, mime, sample_rate, bit_depth, lossless, added_at, updated_at)
				VALUES (?, 1, ?, ?, 10, 0, ?, ?, 'The Testers', ?, 1, 180000, 'flac', 'flac', 'audio/flac', 96000, 24, 1, 0, 0)`,
				id, filepath.Join(dir, fmt.Sprintf("A%d", a), fmt.Sprintf("%d.flac", tr)), fmt.Sprintf("A%d", a), a,
				fmt.Sprintf("Song %d.%d", a, tr), tr)
			exec(`INSERT INTO track_artist(track_id, artist_id, role, position) VALUES (?, 1, 'artist', 0)`, id)
			exec(`INSERT INTO track_genre(track_id, genre_id) VALUES (?, 1)`, id)
			exec(`INSERT INTO track_fts(rowid, title, artist, album) VALUES (?, ?, 'The Testers', ?)`, id,
				fmt.Sprintf("Song %d.%d", a, tr), fmt.Sprintf("Album %d", a))
		}
	}
	exec(`INSERT INTO artist_fts(rowid, name) VALUES (1, 'The Testers')`)

	cfg, _ := config.Load(config.Options{})
	bus := events.New()
	lib := library.New(db)
	reg := playback.NewRegistry(db, bus, zerolog.Nop())
	pb := playback.NewService(ctx, db, lib, reg, bus, zerolog.Nop(), func(playback.PlayerInfo) string { return "" })
	// A ListenBrainz API that accepts the token "good".
	lbAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/1/validate-token" || r.Header.Get("Authorization") != "Token good" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"valid": true, "user_name": "tester"}`))
	}))
	t.Cleanup(lbAPI.Close)
	api := &API{
		Log: zerolog.Nop(), Config: cfg, Library: lib, Bus: bus, Playback: pb, Context: ctx, Version: "test",
		Scanner:      scanner.New(db, artwork.New(db, dir, zerolog.Nop()), bus, zerolog.Nop(), scanner.Options{}),
		ListenBrainz: listenbrainz.New(db, zerolog.Nop(), listenbrainz.Options{URL: lbAPI.URL}),
	}
	var au *Auth
	if withAuth {
		svc := auth.New(db, auth.WithParams(auth.Params{Memory: 64, Time: 1, Threads: 1, SaltLen: 16, KeyLen: 32}))
		if _, err := svc.LoadKey(ctx, filepath.Join(dir, auth.KeyFile)); err != nil {
			t.Fatal(err)
		}
		clientIP, _ := netutil.NewClientIP([]string{"127.0.0.1"}) // tests may act as a proxy
		au = &Auth{Service: svc, Limiter: auth.NewLoginLimiter(nil), ClientIP: clientIP, Log: zerolog.Nop()}
		api.Auth = au
	}
	mux := http.NewServeMux()
	api.Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(func() {
		srv.Close()
		cancel()
		pb.Wait()
		db.Close()
	})
	return &testServer{Server: srv, api: api, db: db, au: au}
}

func (s *testServer) do(t *testing.T, method, path string, body any, want int) map[string]any {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, s.URL+Prefix+path, rd)
	req.Header = s.header()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != want {
		t.Fatalf("%s %s: status %d, want %d: %s", method, path, resp.StatusCode, want, data)
	}
	var out map[string]any
	_ = json.Unmarshal(data, &out)
	return out
}

func TestLibraryEndpoints(t *testing.T) { forAuthModes(t, testLibraryEndpoints) }

//nolint:thelper // a test body that forAuthModes runs in each auth mode, not a helper
func testLibraryEndpoints(t *testing.T, s *testServer) {
	page := s.do(t, "GET", "/albums?limit=1&sort=year&order=desc", nil, 200)
	items := page["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["title"] != "Album 2" || page["total"].(float64) != 2 ||
		page["next"] == nil {
		t.Fatalf("albums page: %v", page)
	}
	next := s.do(t, "GET", "/albums?limit=1&sort=year&order=desc&cursor="+page["next"].(string), nil, 200)
	if next["items"].([]any)[0].(map[string]any)["title"] != "Album 1" || next["next"] != nil {
		t.Fatalf("second page: %v", next)
	}
	if hires := s.do(t, "GET", "/albums?format=hires", nil, 200); hires["total"].(float64) != 2 {
		t.Errorf("hires filter: %v", hires["total"])
	}
	album := s.do(t, "GET", "/albums/1", nil, 200)
	discs := album["discs"].([]any)
	if len(discs) != 1 || len(discs[0].(map[string]any)["tracks"].([]any)) != 3 {
		t.Fatalf("album: %v", album)
	}
	if e := s.do(t, "GET", "/albums/99", nil, 404); e["error"].(map[string]any)["code"] != "not_found" {
		t.Errorf("error body: %v", e)
	}
	s.do(t, "GET", "/albums/abc", nil, 400)
	s.do(t, "GET", "/albums?sort=bogus", nil, 400)
	for _, list := range []string{"/albums", "/artists", "/history"} {
		s.do(t, "GET", list+"?cursor=bogus", nil, 400)
	}

	artist := s.do(t, "GET", "/artists/1", nil, 200)
	if len(artist["albums"].([]any)) != 2 {
		t.Errorf("artist: %v", artist)
	}
	if arts := s.do(t, "GET", "/artists", nil, 200); arts["total"].(float64) != 1 {
		t.Errorf("artists: %v", arts)
	}
	search := s.do(t, "GET", "/search?q=song%202", nil, 200)
	if len(search["tracks"].([]any)) != 4 || len(search["albums"].([]any)) != 0 {
		t.Errorf("search: %v", search)
	}
	if g := s.do(t, "GET", "/genres", nil, 200); len(g["items"].([]any)) != 1 {
		t.Errorf("genres: %v", g)
	}
	root := s.do(t, "GET", "/folders", nil, 200)
	if len(root["folders"].([]any)) != 1 {
		t.Fatalf("folders: %v", root)
	}
	f := s.do(t, "GET", "/folders?path=1", nil, 200)
	if len(f["folders"].([]any)) != 2 {
		t.Fatalf("folder 1: %v", f)
	}
	f = s.do(t, "GET", "/folders?path=1/A2", nil, 200)
	if len(f["tracks"].([]any)) != 3 || f["parent"] != "1" {
		t.Fatalf("folder 1/A2: %v", f)
	}
	if st := s.do(t, "GET", "/library/stats", nil, 200); st["tracks"].(float64) != 6 {
		t.Errorf("stats: %v", st)
	}
	name := artist["name"].(string)
	m := s.do(t, "POST", "/library/match", map[string]any{"items": []map[string]string{
		{"artist": name, "album": "Album 2 (Remastered)"}, {"artist": "Nobody"},
	}}, 200)
	if got := fmt.Sprint(m["results"]); got != "[map[albumId:2 artistId:1] map[]]" {
		t.Errorf("match: %s", got)
	}
	s.do(t, "POST", "/library/match", map[string]any{"items": make([]map[string]string, 51)}, 400)
	s.do(t, "GET", "/nope", nil, 404)
}

func TestBrowserPlayback(t *testing.T) { forAuthModes(t, testBrowserPlayback) }

//nolint:thelper // a test body that forAuthModes runs in each auth mode, not a helper
func testBrowserPlayback(t *testing.T, s *testServer) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(s.URL, "http") + Prefix + "/events?client=test-client&player=1&name=Tab"
	conn, resp, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: s.header()})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Body != nil {
		resp.Body.Close()
	}
	defer func() { _ = conn.CloseNow() }()
	read := func(typ string) map[string]any {
		t.Helper()
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				t.Fatalf("waiting for %s: %v", typ, err)
			}
			var m map[string]any
			_ = json.Unmarshal(data, &m)
			if m["type"] == typ {
				return m
			}
		}
	}
	hello := read("hello")
	if hello["data"].(map[string]any)["playerId"] != "browser:test-client" {
		t.Fatalf("hello: %v", hello)
	}
	// Wait for the registry to see the player.
	deadline := time.Now().Add(2 * time.Second)
	for {
		d := s.do(t, "GET", "/devices", nil, 200)
		if len(d["items"].([]any)) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("browser player not registered")
		}
		time.Sleep(10 * time.Millisecond)
	}
	dev := "/sessions/browser:test-client"
	s.do(t, "POST", dev+"/queue", map[string]any{"albumId": 1, "mode": "replace", "play": true}, 200)
	cmd := read(events.BrowserCommand)["data"].(map[string]any)
	if cmd["cmd"] != "load" || !strings.HasPrefix(cmd["url"].(string), "/stream/11?") || cmd["autoplay"] != true {
		t.Fatalf("load command: %v", cmd)
	}
	status, _ := json.Marshal(map[string]any{"type": "browser.status", "data": map[string]any{
		"state": "playing", "url": cmd["url"], "positionMs": 1000, "durationMs": 180000, "volume": 80,
	}})
	if err := conn.Write(ctx, websocket.MessageText, status); err != nil {
		t.Fatal(err)
	}
	for {
		st := read(events.PlayerState)["data"].(map[string]any)
		if st["state"] == "playing" {
			if st["track"].(map[string]any)["id"].(float64) != 11 || st["volume"].(float64) != 80 {
				t.Fatalf("state: %v", st)
			}
			break
		}
	}
	s.do(t, "POST", dev+"/next", nil, 200)
	if cmd := read(events.BrowserCommand)["data"].(map[string]any); !strings.HasPrefix(
		cmd["url"].(string),
		"/stream/12?",
	) {
		t.Fatalf("next: %v", cmd)
	}
	s.do(t, "POST", dev+"/seek", map[string]any{"positionMs": 5000}, 200)
	if cmd := read(events.BrowserCommand)["data"].(map[string]any); cmd["cmd"] != "seek" ||
		cmd["positionMs"].(float64) != 5000 {
		t.Fatalf("seek: %v", cmd)
	}
	s.do(t, "GET", dev+"/queue?cursor=bogus", nil, 400)
	q := s.do(t, "GET", dev+"/queue", nil, 200)
	if q["total"].(float64) != 3 || q["index"].(float64) != 1 {
		t.Fatalf("queue: %v", q)
	}
	s.do(t, "PATCH", dev+"/queue", map[string]any{"move": map[string]int{"from": 2, "to": 0}}, 200)
	s.do(t, "PUT", dev+"/mode", map[string]any{"repeat": "all"}, 200)
	s.do(t, "PUT", dev+"/volume", map[string]any{"volume": 150}, 400)
	s.do(t, "POST", "/sessions/nope/play", nil, 404)
	s.do(t, "DELETE", dev+"/queue", nil, 200)
	if snap := s.do(t, "GET", dev, nil, 200); snap["queueLength"].(float64) != 0 {
		t.Fatalf("after clear: %v", snap)
	}

	// A playlist can be queued.
	pl := s.do(t, "POST", "/playlists", map[string]any{"name": "Mix", "trackIds": []int64{22, 11, 22}}, 201)
	s.do(t, "POST", dev+"/queue", map[string]any{"playlistId": pl["id"], "mode": "replace"}, 200)
	if snap := s.do(t, "GET", dev, nil, 200); snap["queueLength"].(float64) != 3 {
		t.Fatalf("queued playlist: %v", snap)
	}
	s.do(t, "POST", dev+"/queue", map[string]any{"playlistId": 999, "mode": "append"}, 404)
}

func TestPlaylistEndpoints(t *testing.T) { forAuthModes(t, testPlaylistEndpoints) }

//nolint:thelper // a test body that forAuthModes runs in each auth mode, not a helper
func testPlaylistEndpoints(t *testing.T, s *testServer) {
	ids := func(p map[string]any) string {
		out := make([]string, 0, len(p["tracks"].([]any)))
		for _, tr := range p["tracks"].([]any) {
			out = append(out, fmt.Sprint(tr.(map[string]any)["id"]))
		}
		return strings.Join(out, " ")
	}
	p := s.do(t, "POST", "/playlists", map[string]any{"name": "Road trip", "trackIds": []int64{11, 12}}, 201)
	path := fmt.Sprintf("/playlists/%v", p["id"])
	if p["trackCount"].(float64) != 2 || p["durationMs"].(float64) != 360000 || p["readOnly"] != false {
		t.Fatalf("created: %v", p)
	}
	p = s.do(t, "POST", path+"/items", map[string]any{"trackIds": []int64{21}, "position": 1}, 200)
	if ids(p) != "11 21 12" {
		t.Fatalf("after insert: %s", ids(p))
	}
	s.do(t, "POST", path+"/items", map[string]any{"trackIds": []int64{13}}, 200)
	p = s.do(t, "PATCH", path+"/items", map[string]any{"move": map[string]int{"from": 3, "to": 0}}, 200)
	if ids(p) != "13 11 21 12" {
		t.Fatalf("after move: %s", ids(p))
	}
	p = s.do(t, "PATCH", path+"/items", map[string]any{"remove": []int{1, 2}}, 200)
	if ids(p) != "13 12" {
		t.Fatalf("after remove: %s", ids(p))
	}
	if p = s.do(t, "PATCH", path, map[string]any{"name": "Night drive"}, 200); p["name"] != "Night drive" {
		t.Fatalf("rename: %v", p)
	}
	list := s.do(t, "GET", "/playlists", nil, 200)["items"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["name"] != "Night drive" {
		t.Fatalf("list: %v", list)
	}

	req, _ := http.NewRequest(http.MethodGet, s.URL+Prefix+path+"/export.m3u8", nil)
	req.Header = s.header()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.Header.Get("Content-Type") != "audio/x-mpegurl; charset=utf-8" ||
		!strings.Contains(resp.Header.Get("Content-Disposition"), "Night%20drive.m3u8") ||
		!strings.HasPrefix(string(body), "#EXTM3U\n#PLAYLIST:Night drive\n#EXTINF:180,The Testers - Song 1.3\n") {
		t.Errorf("export: %s %s\n%s", resp.Header.Get("Content-Type"), resp.Header.Get("Content-Disposition"), body)
	}

	for _, c := range []struct {
		method, path string
		body         any
		want         int
	}{
		{"POST", "/playlists", map[string]any{"name": " "}, 400},
		{"POST", path + "/items", map[string]any{"trackIds": []int64{999}}, 404},
		{"POST", path + "/items", map[string]any{}, 400},
		{"PATCH", path + "/items", map[string]any{}, 400},
		{"PATCH", path + "/items", map[string]any{"remove": []int{9}}, 400},
		{"GET", "/playlists/999", nil, 404},
	} {
		s.do(t, c.method, c.path, c.body, c.want)
	}
	if _, err := s.db.W.Exec(`INSERT INTO playlist(id, name, source_path, created_at, updated_at)
		VALUES (50, 'Imported', '/music/list.m3u', 0, 0)`); err != nil {
		t.Fatal(err)
	}
	if e := s.do(t, "DELETE", "/playlists/50", nil, 403); e["error"].(map[string]any)["code"] != "read_only" {
		t.Errorf("read-only error: %v", e)
	}
	s.do(t, "DELETE", path, nil, 204)
	s.do(t, "GET", path, nil, 404)

	// Playlists take the same sources as the queue.
	p = s.do(t, "POST", "/playlists", map[string]any{"name": "Album 2", "albumId": 2}, 201)
	if ids(p) != "21 22 23" {
		t.Fatalf("created from an album: %s", ids(p))
	}
	p = s.do(t, "POST", fmt.Sprintf("/playlists/%v/items", p["id"]), map[string]any{"albumId": 1, "position": 0}, 200)
	if ids(p) != "11 12 13 21 22 23" {
		t.Fatalf("album added: %s", ids(p))
	}
	if p = s.do(t, "POST", "/playlists", map[string]any{"name": "Empty"}, 201); p["trackCount"].(float64) != 0 {
		t.Fatalf("empty playlist: %v", p)
	}
}

func TestSwitchRoot(t *testing.T) { forAuthModes(t, testSwitchRoot) }

//nolint:thelper // a test body that forAuthModes runs in each auth mode, not a helper
func testSwitchRoot(t *testing.T, s *testServer) {
	updateID := func() float64 {
		t.Helper()
		return s.do(t, "GET", "/library/stats", nil, 200)["updateId"].(float64)
	}
	// The current state changes nothing and starts no scan.
	before := updateID()
	if r := s.do(
		t,
		"PATCH",
		"/roots/1",
		map[string]any{"enabled": true},
		200,
	); r["enabled"] != true ||
		r["available"] != true {
		t.Fatalf("no-op switch: %v", r)
	}
	if updateID() != before {
		t.Error("a no-op switch bumped the update id")
	}

	r := s.do(t, "PATCH", "/roots/1", map[string]any{"enabled": false}, 200)
	if r["id"].(float64) != 1 || r["name"] != "music" || r["enabled"] != false || r["available"] != true {
		t.Fatalf("switch off: %v", r)
	}
	if updateID() <= before {
		t.Error("switching off did not bump the update id")
	}
	if a := s.do(t, "GET", "/albums", nil, 200); a["total"].(float64) != 0 {
		t.Errorf("albums of a switched-off root: %v", a["total"])
	}
	if st := s.do(t, "GET", "/scan", nil, 200); st["startedAt"] != nil {
		t.Errorf("switching off started a scan: %v", st)
	}
	dirs := s.do(t, "GET", "/settings", nil, 200)["musicDirs"].([]any)
	if len(dirs) != 1 || dirs[0].(map[string]any)["enabled"] != false {
		t.Errorf("settings after switch off: %v", dirs)
	}

	s.do(t, "PATCH", "/roots/99", map[string]any{"enabled": true}, 404)
	s.do(t, "PATCH", "/roots/abc", map[string]any{"enabled": true}, 400)
	s.do(t, "PATCH", "/roots/1", map[string]any{}, 400)
	s.do(t, "PATCH", "/roots/1", map[string]any{"enabled": "yes"}, 400)
	s.do(t, "PATCH", "/roots/1", map[string]any{"enabled": true, "path": "/path/to/music"}, 400)

	if r := s.do(t, "PATCH", "/roots/1", map[string]any{"enabled": true}, 200); r["enabled"] != true {
		t.Fatalf("switch on: %v", r)
	}
	// Switching on scans; wait for it so that it doesn't outlive the test.
	start := time.Now()
	for {
		st := s.do(t, "GET", "/scan", nil, 200)
		if st["finishedAt"] != nil && st["running"] == false {
			break
		}
		if time.Since(start) > 5*time.Second {
			t.Fatalf("switching on started no scan: %v", st)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestListenBrainzSettings(t *testing.T) { forAuthModes(t, testListenBrainzSettings) }

//nolint:thelper // a test body that forAuthModes runs in each auth mode, not a helper
func testListenBrainzSettings(t *testing.T, s *testServer) {
	lb := func(m map[string]any) map[string]any { return m["listenBrainz"].(map[string]any) }
	if got := lb(s.do(t, "GET", "/settings", nil, 200)); got["enabled"] != false {
		t.Fatalf("default: %v", got)
	}
	s.do(t, "PUT", "/settings", map[string]any{"listenBrainz": map[string]any{"token": "wrong"}}, 400)
	// A request refused for another field stores no token.
	s.do(t, "PUT", "/settings", map[string]any{
		"listenBrainz": map[string]any{"token": "good"},
		"replayGain":   map[string]any{"mode": "loud"},
	}, 400)
	s.do(t, "PUT", "/settings", map[string]any{
		"listenBrainz": map[string]any{"token": "good"},
		"musicDirs":    []string{"/path/to/missing"},
	}, 400)
	if got := lb(s.do(t, "GET", "/settings", nil, 200)); got["enabled"] != false {
		t.Fatalf("after a refused request: %v", got)
	}
	got := lb(s.do(t, "PUT", "/settings", map[string]any{"listenBrainz": map[string]any{"token": "good"}}, 200))
	if got["enabled"] != true || got["user"] != "tester" || got["token"] != nil {
		t.Errorf("connected: %v", got)
	}
	if got := lb(
		s.do(t, "PUT", "/settings", map[string]any{"listenBrainz": map[string]any{"token": ""}}, 200),
	); got["enabled"] != false {
		t.Errorf("disconnected: %v", got)
	}
}

func TestReplayGainSettings(t *testing.T) { forAuthModes(t, testReplayGainSettings) }

//nolint:thelper // a test body that forAuthModes runs in each auth mode, not a helper
func testReplayGainSettings(t *testing.T, s *testServer) {
	rg := s.do(t, "GET", "/settings", nil, 200)["replayGain"].(map[string]any)
	if rg["mode"] != "off" || rg["preventClipping"] != true {
		t.Fatalf("defaults: %v", rg)
	}
	set := s.do(t, "PUT", "/settings", map[string]any{
		"replayGain": map[string]any{"mode": "album", "preamp": 3, "preventClipping": false},
	}, 200)
	if rg := set["replayGain"].(map[string]any); rg["mode"] != "album" || rg["preamp"] != 3.0 ||
		rg["preventClipping"] != false {
		t.Errorf("after update: %v", rg)
	}
	s.do(t, "PUT", "/settings", map[string]any{"replayGain": map[string]any{"mode": "loud"}}, 400)
	s.do(t, "PUT", "/settings", map[string]any{"replayGain": map[string]any{"mode": "track", "preamp": 99}}, 400)
	if rg := s.do(t, "GET", "/settings", nil, 200)["replayGain"].(map[string]any); rg["mode"] != "album" {
		t.Errorf("a rejected update changed the settings: %v", rg)
	}
}
