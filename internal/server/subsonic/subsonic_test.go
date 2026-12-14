package subsonic

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rs/zerolog"

	"github.com/brassy/brassy/internal/artwork"
	"github.com/brassy/brassy/internal/config"
	"github.com/brassy/brassy/internal/events"
	"github.com/brassy/brassy/internal/library"
	"github.com/brassy/brassy/internal/scanner"
	"github.com/brassy/brassy/internal/store"
	"github.com/brassy/brassy/internal/stream"
)

type testServer struct {
	*httptest.Server
	t *testing.T
}

// newTestServer serves a library of two albums by one artist, three tracks each
// (ids 11–13 and 21–23). Track 11 has a file on disk. Each setup function can change the API
// before it is mounted.
func newTestServer(t *testing.T, setup ...func(*API, *store.DB)) *testServer {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	dir := t.TempDir()
	db, err := store.Open(ctx, filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.W.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO library_root(id, path, name) VALUES (1, ?, 'music')`, dir)
	exec(`INSERT INTO artist(id, name, sort_name, name_key) VALUES (1, 'The Testers', 'Testers, The', 'the testers')`)
	exec(`INSERT INTO artist(id, name, sort_name, name_key) VALUES (2, '4 Tops', '4 Tops', '4 tops')`)
	exec(`INSERT INTO genre(id, name) VALUES (1, 'Rock')`)
	for a := 1; a <= 2; a++ {
		exec(
			`INSERT INTO album(id, title, sort_title, album_artist, year, group_key, track_count, duration_ms, added_at, updated_at)
			VALUES (?, ?, ?, 'The Testers', ?, ?, 3, 540000, ?, 0)`,
			a,
			fmt.Sprintf("Album %d", a),
			fmt.Sprintf("Album %d", a),
			2000+a,
			fmt.Sprint(a),
			1700000000+a,
		)
		exec(`INSERT INTO album_artist(album_id, artist_id, position) VALUES (?, 1, 0)`, a)
		exec(
			`INSERT INTO album_fts(rowid, title, album_artist) VALUES (?, ?, 'The Testers')`,
			a,
			fmt.Sprintf("Album %d", a),
		)
		for tr := 1; tr <= 3; tr++ {
			id := a*10 + tr
			exec(`INSERT INTO track(id, root_id, path, rel_dir, size, mtime, album_id, title, artist, track_no, disc_no,
				duration_ms, codec, container, mime, sample_rate, bit_depth, channels, bitrate, lossless, added_at, updated_at)
				VALUES (?, 1, ?, ?, 10, 0, ?, ?, 'The Testers', ?, 1, 180000, 'flac', 'flac', 'audio/flac', 96000, 24, 2, 3000, 1, 0, 0)`,
				id, filepath.Join(dir, fmt.Sprintf("A%d", a), fmt.Sprintf("%d.flac", tr)), fmt.Sprintf("A%d", a), a,
				fmt.Sprintf("Song %d.%d", a, tr), tr)
			exec(`INSERT INTO track_artist(track_id, artist_id, role, position) VALUES (?, 1, 'artist', 0)`, id)
			exec(`INSERT INTO track_genre(track_id, genre_id) VALUES (?, 1)`, id)
			exec(`INSERT INTO track_fts(rowid, title, artist, album) VALUES (?, ?, 'The Testers', ?)`, id,
				fmt.Sprintf("Song %d.%d", a, tr), fmt.Sprintf("Album %d", a))
		}
	}
	exec(`INSERT INTO artist_fts(rowid, name) VALUES (1, 'The Testers')`)
	if err := os.MkdirAll(filepath.Join(dir, "A1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "A1", "1.flac"), []byte("0123456789"), 0o644); err != nil {
		t.Fatal(err)
	}

	lib := library.New(db)
	art := artwork.New(db, dir, zerolog.Nop())
	api := &API{
		Log: zerolog.Nop(), Library: lib, Context: ctx, ServerVersion: "test",
		Config:  config.SubsonicConfig{Enabled: true, Username: "admin", Password: "sesame", APIKey: "key123"},
		Scanner: scanner.New(db, art, events.New(), zerolog.Nop(), scanner.Options{}),
		Streams: &stream.Handler{Library: lib, Log: zerolog.Nop()},
		Artwork: art,
	}
	for _, f := range setup {
		f(api, db)
	}
	mux := http.NewServeMux()
	api.Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &testServer{Server: srv, t: t}
}

// get calls an endpoint with password auth and JSON output, and returns the
// decoded subsonic-response.
func (s *testServer) get(endpoint string, params ...string) map[string]any {
	s.t.Helper()
	q := url.Values{"u": {"admin"}, "p": {"sesame"}, "v": {"1.16.1"}, "c": {"test"}, "f": {"json"}}
	for i := 0; i+1 < len(params); i += 2 {
		q.Add(params[i], params[i+1])
	}
	return s.raw(endpoint, q)
}

func (s *testServer) raw(endpoint string, q url.Values) map[string]any {
	s.t.Helper()
	resp, err := http.Get(s.URL + "/rest/" + endpoint + "?" + q.Encode())
	if err != nil {
		s.t.Fatal(err)
	}
	defer resp.Body.Close()
	var body map[string]map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		s.t.Fatalf("%s: %v", endpoint, err)
	}
	return body["subsonic-response"]
}

// okResp fails unless r is a successful response.
func okResp(t *testing.T, r map[string]any) map[string]any {
	t.Helper()
	if r["status"] != "ok" {
		t.Fatalf("status %v: %v", r["status"], r["error"])
	}
	return r
}

func errCode(r map[string]any) float64 {
	if e, ok := r["error"].(map[string]any); ok {
		return e["code"].(float64)
	}
	return -1
}

func list(v any, key string) []any {
	m, _ := v.(map[string]any)
	l, _ := m[key].([]any)
	return l
}

func obj(v any, key string) map[string]any {
	m, _ := v.(map[string]any)
	o, _ := m[key].(map[string]any)
	return o
}

func TestAuth(t *testing.T) {
	s := newTestServer(t)
	sum := md5.Sum([]byte("sesame" + "abc"))
	token := hex.EncodeToString(sum[:])
	cases := []struct {
		name string
		q    url.Values
		code float64
	}{
		{"password", url.Values{"u": {"admin"}, "p": {"sesame"}}, -1},
		{"hex password", url.Values{"u": {"admin"}, "p": {"enc:" + hex.EncodeToString([]byte("sesame"))}}, -1},
		{"token", url.Values{"u": {"admin"}, "t": {token}, "s": {"abc"}}, -1},
		{"api key", url.Values{"apiKey": {"key123"}}, -1},
		{"wrong password", url.Values{"u": {"admin"}, "p": {"nope"}}, codeWrongCredentials},
		{"wrong user", url.Values{"u": {"root"}, "p": {"sesame"}}, codeWrongCredentials},
		{"wrong token", url.Values{"u": {"admin"}, "t": {token}, "s": {"abd"}}, codeWrongCredentials},
		{"wrong api key", url.Values{"apiKey": {"nope"}}, codeInvalidAPIKey},
		{"api key and user", url.Values{"apiKey": {"key123"}, "u": {"admin"}}, codeConflictingAuth},
		{"no user", url.Values{"p": {"sesame"}}, codeMissing},
		{"no password", url.Values{"u": {"admin"}}, codeMissing},
	}
	for _, tc := range cases {
		tc.q.Set("f", "json")
		r := s.raw("ping", tc.q)
		if got := errCode(r); got != tc.code {
			t.Errorf("%s: code %v, want %v", tc.name, got, tc.code)
		}
		if tc.code < 0 && r["status"] != "ok" {
			t.Errorf("%s: status %v", tc.name, r["status"])
		}
	}
	// The extensions are public.
	r := okResp(t, s.raw("getOpenSubsonicExtensions", url.Values{"f": {"json"}}))
	if r["openSubsonic"] != true || r["type"] != "brassy" || r["version"] != APIVersion ||
		r["serverVersion"] != "test" {
		t.Errorf("envelope: %v", r)
	}
	if exts, _ := r["openSubsonicExtensions"].([]any); len(exts) != 2 {
		t.Errorf("extensions: %v", r["openSubsonicExtensions"])
	}
}

func TestXMLAndPost(t *testing.T) {
	s := newTestServer(t)
	resp, err := http.PostForm(s.URL+"/rest/getAlbum.view", url.Values{"u": {"admin"}, "p": {"sesame"}, "id": {"al-1"}})
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/xml") {
		t.Errorf("content type %q", ct)
	}
	body, _ := io.ReadAll(resp.Body)
	var doc struct {
		XMLName xml.Name `xml:"subsonic-response"`
		Status  string   `xml:"status,attr"`
		Album   struct {
			ID    string `xml:"id,attr"`
			Name  string `xml:"name,attr"`
			Songs []struct {
				ID     string `xml:"id,attr"`
				Genres []struct {
					Name string `xml:"name,attr"`
				} `xml:"genres"`
			} `xml:"song"`
		} `xml:"album"`
	}
	if err := xml.Unmarshal(body, &doc); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	if doc.Status != "ok" || doc.Album.ID != "al-1" || doc.Album.Name != "Album 1" || len(doc.Album.Songs) != 3 {
		t.Fatalf("album: %s", body)
	}
	if doc.Album.Songs[0].ID != "tr-11" || len(doc.Album.Songs[0].Genres) != 1 ||
		doc.Album.Songs[0].Genres[0].Name != "Rock" {
		t.Errorf("song: %+v", doc.Album.Songs[0])
	}
	if !strings.Contains(string(body), `xmlns="http://subsonic.org/restapi"`) {
		t.Errorf("namespace missing: %s", body)
	}
}

func TestBrowse(t *testing.T) {
	s := newTestServer(t)
	folders := list(okResp(t, s.get("getMusicFolders"))["musicFolders"], "musicFolder")
	if len(folders) != 1 || folders[0].(map[string]any)["name"] != "music" {
		t.Errorf("folders: %v", folders)
	}

	idx := list(okResp(t, s.get("getArtists"))["artists"], "index")
	if len(idx) != 1 || idx[0].(map[string]any)["name"] != "T" {
		t.Fatalf("index: %v", idx)
	}
	ar := list(idx[0], "artist")[0].(map[string]any)
	if ar["id"] != "ar-1" || ar["albumCount"] != 2.0 || ar["sortName"] != "Testers, The" {
		t.Errorf("artist: %v", ar)
	}
	if list(okResp(t, s.get("getIndexes"))["indexes"], "index") == nil {
		t.Error("getIndexes has no index")
	}

	artist := obj(okResp(t, s.get("getArtist", "id", "ar-1")), "artist")
	if albums := list(artist, "album"); len(albums) != 2 || albums[0].(map[string]any)["artistId"] != "ar-1" {
		t.Errorf("artist albums: %v", artist)
	}

	album := obj(okResp(t, s.get("getAlbum", "id", "al-2")), "album")
	if album["songCount"] != 3.0 || album["duration"] != 540.0 || album["year"] != 2002.0 || album["genre"] != "Rock" ||
		album["created"] != "2023-11-14T22:13:22Z" {
		t.Errorf("album: %v", album)
	}
	songs := list(album, "song")
	if len(songs) != 3 {
		t.Fatalf("songs: %v", songs)
	}
	sg := songs[0].(map[string]any)
	if sg["id"] != "tr-21" || sg["parent"] != "al-2" || sg["albumId"] != "al-2" || sg["artistId"] != "ar-1" ||
		sg["suffix"] != "flac" || sg["contentType"] != "audio/flac" || sg["duration"] != 180.0 || sg["path"] != "A2/1.flac" ||
		sg["samplingRate"] != 96000.0 || sg["bitDepth"] != 24.0 || sg["type"] != "music" || sg["isDir"] != false {
		t.Errorf("song: %v", sg)
	}

	if obj(okResp(t, s.get("getSong", "id", "tr-12")), "song")["title"] != "Song 1.2" {
		t.Error("getSong")
	}
	if r := s.get("getSong", "id", "tr-99"); errCode(r) != codeNotFound {
		t.Errorf("missing song: %v", r)
	}
	if r := s.get("getAlbum"); errCode(r) != codeMissing {
		t.Errorf("missing id: %v", r)
	}

	dir := obj(okResp(t, s.get("getMusicDirectory", "id", "ar-1")), "directory")
	if children := list(dir, "child"); len(children) != 2 || children[0].(map[string]any)["isDir"] != true {
		t.Errorf("artist directory: %v", dir)
	}
	dir = obj(okResp(t, s.get("getMusicDirectory", "id", "al-1")), "directory")
	if children := list(dir, "child"); len(children) != 3 || dir["parent"] != "ar-1" {
		t.Errorf("album directory: %v", dir)
	}

	g := list(okResp(t, s.get("getGenres"))["genres"], "genre")
	if len(g) != 1 || g[0].(map[string]any)["value"] != "Rock" || g[0].(map[string]any)["songCount"] != 6.0 {
		t.Errorf("genres: %v", g)
	}
	okResp(t, s.get("getArtistInfo2", "id", "ar-1"))
	okResp(t, s.get("getAlbumInfo2", "id", "al-1"))
}

func TestListsAndAnnotations(t *testing.T) {
	s := newTestServer(t)
	albums := func(params ...string) []any {
		t.Helper()
		return list(okResp(t, s.get("getAlbumList2", params...))["albumList2"], "album")
	}
	ids := func(l []any) string {
		out := make([]string, 0, len(l))
		for _, v := range l {
			out = append(out, v.(map[string]any)["id"].(string))
		}
		return strings.Join(out, ",")
	}
	if got := ids(albums("type", "newest")); got != "al-2,al-1" {
		t.Errorf("newest: %s", got)
	}
	if got := ids(albums("type", "alphabeticalByName", "size", "1", "offset", "1")); got != "al-2" {
		t.Errorf("alphabetical page 2: %s", got)
	}
	if got := ids(albums("type", "byYear", "fromYear", "2010", "toYear", "2000")); got != "al-2,al-1" {
		t.Errorf("byYear reversed: %s", got)
	}
	if got := ids(albums("type", "byYear", "fromYear", "2002", "toYear", "2002")); got != "al-2" {
		t.Errorf("byYear: %s", got)
	}
	if got := ids(albums("type", "byGenre", "genre", "rock")); got != "al-1,al-2" {
		t.Errorf("byGenre: %s", got)
	}
	if got := ids(albums("type", "byGenre", "genre", "Jazz")); got != "" {
		t.Errorf("unknown genre: %s", got)
	}
	if got := ids(albums("type", "frequent")); got != "" {
		t.Errorf("frequent before plays: %s", got)
	}
	if r := s.get("getAlbumList2", "type", "nope"); errCode(r) != codeGeneric {
		t.Errorf("unknown type: %v", r)
	}

	// Plays
	okResp(t, s.get("scrobble", "id", "tr-21", "id", "tr-22", "time", "1700000000000"))
	okResp(t, s.get("scrobble", "id", "tr-21"))
	okResp(t, s.get("scrobble", "id", "tr-11", "submission", "false"))
	if got := ids(albums("type", "frequent")); got != "al-2" {
		t.Errorf("frequent: %s", got)
	}
	if got := ids(albums("type", "recent")); got != "al-2" {
		t.Errorf("recent: %s", got)
	}
	sg := obj(okResp(t, s.get("getSong", "id", "tr-21")), "song")
	if sg["playCount"] != 2.0 || sg["played"] == nil {
		t.Errorf("played song: %v", sg)
	}
	if al := obj(okResp(t, s.get("getAlbum", "id", "al-2")), "album"); al["playCount"] != 3.0 {
		t.Errorf("album play count: %v", al["playCount"])
	}

	// Stars and ratings
	okResp(t, s.get("star", "id", "tr-12", "albumId", "al-1", "artistId", "ar-1"))
	okResp(t, s.get("star", "id", "al-2"))
	st := obj(okResp(t, s.get("getStarred2")), "starred2")
	if len(list(st, "artist")) != 1 || len(list(st, "album")) != 2 || len(list(st, "song")) != 1 {
		t.Errorf("starred2: %v", st)
	}
	if got := ids(albums("type", "starred")); !strings.Contains(got, "al-1") || !strings.Contains(got, "al-2") {
		t.Errorf("starred albums: %s", got)
	}
	okResp(t, s.get("unstar", "albumId", "al-2"))
	if st := obj(okResp(t, s.get("getStarred")), "starred"); len(list(st, "album")) != 1 {
		t.Errorf("starred after unstar: %v", st)
	}
	if sg := obj(okResp(t, s.get("getSong", "id", "tr-12")), "song"); sg["starred"] == nil {
		t.Errorf("starred song: %v", sg)
	}
	if r := s.get("star", "albumId", "tr-11"); errCode(r) != codeNotFound {
		t.Errorf("star track as album: %v", r)
	}

	okResp(t, s.get("setRating", "id", "al-1", "rating", "4"))
	okResp(t, s.get("setRating", "id", "tr-11", "rating", "5"))
	if got := ids(albums("type", "highest")); got != "al-1" {
		t.Errorf("highest: %s", got)
	}
	if sg := obj(okResp(t, s.get("getSong", "id", "tr-11")), "song"); sg["userRating"] != 5.0 {
		t.Errorf("rated song: %v", sg)
	}
	okResp(t, s.get("setRating", "id", "tr-11", "rating", "0"))
	if sg := obj(okResp(t, s.get("getSong", "id", "tr-11")), "song"); sg["userRating"] != nil {
		t.Errorf("unrated song: %v", sg)
	}
	if r := s.get("setRating", "id", "tr-11", "rating", "6"); errCode(r) != codeGeneric {
		t.Errorf("bad rating: %v", r)
	}

	rs := list(okResp(t, s.get("getRandomSongs", "size", "4"))["randomSongs"], "song")
	if len(rs) != 4 {
		t.Errorf("random songs: %d", len(rs))
	}
	if rs := list(
		okResp(t, s.get("getRandomSongs", "fromYear", "2002", "toYear", "2002"))["randomSongs"],
		"song",
	); len(
		rs,
	) != 3 {
		t.Errorf("random songs by year: %d", len(rs))
	}
	if gs := list(
		okResp(t, s.get("getSongsByGenre", "genre", "Rock", "count", "2", "offset", "4"))["songsByGenre"],
		"song",
	); len(
		gs,
	) != 2 ||
		gs[0].(map[string]any)["id"] != "tr-22" {
		t.Errorf("songs by genre: %v", gs)
	}
}

func TestSearch(t *testing.T) {
	s := newTestServer(t)
	res := obj(okResp(t, s.get("search3", "query", "son", "songCount", "5")), "searchResult3")
	if len(list(res, "song")) != 5 {
		t.Errorf("search songs: %v", res)
	}
	res = obj(okResp(t, s.get("search3", "query", "testers", "songCount", "0")), "searchResult3")
	if len(list(res, "artist")) != 1 || len(list(res, "album")) != 2 || len(list(res, "song")) != 0 {
		t.Errorf("search testers: %v", res)
	}
	// An empty query pages through everything.
	var all []string
	for off := 0; ; off += 4 {
		res = obj(okResp(t, s.get("search3", "query", `""`, "artistCount", "0", "albumCount", "0",
			"songCount", "4", "songOffset", fmt.Sprint(off))), "searchResult3")
		page := list(res, "song")
		for _, sg := range page {
			all = append(all, sg.(map[string]any)["id"].(string))
		}
		if len(page) < 4 {
			break
		}
	}
	if strings.Join(all, ",") != "tr-11,tr-12,tr-13,tr-21,tr-22,tr-23" {
		t.Errorf("sync: %v", all)
	}
	res = obj(okResp(t, s.get("search2", "query", "album")), "searchResult2")
	if albums := list(res, "album"); len(albums) != 2 || albums[0].(map[string]any)["isDir"] != true {
		t.Errorf("search2: %v", res)
	}
	if r := s.get("search3"); errCode(r) != codeMissing {
		t.Errorf("no query: %v", r)
	}
}

func TestPlaylists(t *testing.T) {
	s := newTestServer(t)
	pl := obj(okResp(t, s.get("createPlaylist", "name", "Mix", "songId", "tr-11", "songId", "tr-21")), "playlist")
	id, _ := pl["id"].(string)
	if !strings.HasPrefix(id, "pl-") || pl["songCount"] != 2.0 || pl["owner"] != "admin" ||
		len(list(pl, "entry")) != 2 {
		t.Fatalf("created: %v", pl)
	}
	okResp(t, s.get("updatePlaylist", "playlistId", id, "name", "Mix 2", "songIndexToRemove", "0",
		"songIdToAdd", "tr-12", "songIdToAdd", "tr-13"))
	pl = obj(okResp(t, s.get("getPlaylist", "id", id)), "playlist")
	entries := list(pl, "entry")
	got := make([]string, 0, len(entries))
	for _, e := range entries {
		got = append(got, e.(map[string]any)["id"].(string))
	}
	if pl["name"] != "Mix 2" || strings.Join(got, ",") != "tr-21,tr-12,tr-13" {
		t.Errorf("updated: %v", pl)
	}
	pl = obj(okResp(t, s.get("createPlaylist", "playlistId", id, "songId", "tr-23")), "playlist")
	if pl["songCount"] != 1.0 {
		t.Errorf("replaced: %v", pl)
	}
	if ps := list(okResp(t, s.get("getPlaylists"))["playlists"], "playlist"); len(ps) != 1 {
		t.Errorf("playlists: %v", ps)
	}
	okResp(t, s.get("deletePlaylist", "id", id))
	if r := s.get("getPlaylist", "id", id); errCode(r) != codeNotFound {
		t.Errorf("deleted: %v", r)
	}
	if r := s.get("createPlaylist", "name", "Bad", "songId", "tr-99"); errCode(r) != codeGeneric {
		t.Errorf("unknown song: %v", r)
	}
}

func TestMedia(t *testing.T) {
	s := newTestServer(t)
	q := "u=admin&p=sesame&id=tr-11"
	req, _ := http.NewRequest(http.MethodGet, s.URL+"/rest/stream?"+q, nil)
	req.Header.Set("Range", "bytes=2-4")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent || string(body) != "234" ||
		resp.Header.Get("Content-Type") != "audio/flac" {
		t.Errorf("stream: %d %q %v", resp.StatusCode, body, resp.Header)
	}

	resp, err = http.Get(s.URL + "/rest/download.view?" + q)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.Header.Get("Content-Disposition") != `attachment; filename=1.flac` {
		t.Errorf("download: %v", resp.Header)
	}

	r := s.get("stream", "id", "tr-99")
	if errCode(r) != codeNotFound {
		t.Errorf("missing track: %v", r)
	}
	if r := s.get("getCoverArt", "id", "al-1"); errCode(r) != codeNotFound {
		t.Errorf("album without art: %v", r)
	}

	resp, err = http.Get(s.URL + "/rest/nope?u=admin&p=sesame&f=json")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("unknown endpoint: %d", resp.StatusCode)
	}
}

func TestSystem(t *testing.T) {
	s := newTestServer(t)
	if u := obj(
		okResp(t, s.get("getUser", "username", "admin")),
		"user",
	); u["streamRole"] != true ||
		u["username"] != "admin" {
		t.Errorf("user: %v", u)
	}
	if r := s.get("getUser", "username", "other"); errCode(r) != codeNotFound {
		t.Errorf("other user: %v", r)
	}
	if st := obj(okResp(t, s.get("getScanStatus")), "scanStatus"); st["scanning"] != false || st["count"] != 6.0 {
		t.Errorf("scan status: %v", st)
	}
	if obj(okResp(t, s.get("getLicense")), "license")["valid"] != true {
		t.Error("license")
	}
}

// The albums of a switched-off music folder are left out of lists, search and lookups.
func TestSwitchedOffFolderHidden(t *testing.T) {
	s := newTestServer(t, func(_ *API, db *store.DB) {
		for _, q := range []string{
			`INSERT INTO library_root(id, path, name, enabled) VALUES (2, '/path/to/off', 'off', 0)`,
			`UPDATE track SET root_id = 2 WHERE album_id = 2`,
		} {
			if _, err := db.W.Exec(q); err != nil {
				t.Fatal(err)
			}
		}
	})
	albums := list(okResp(t, s.get("getAlbumList2", "type", "alphabeticalByName"))["albumList2"], "album")
	if len(albums) != 1 || albums[0].(map[string]any)["id"] != "al-1" {
		t.Errorf("album list: %v", albums)
	}
	if r := s.get("getAlbum", "id", "al-2"); errCode(r) != codeNotFound {
		t.Errorf("hidden album: %v", r)
	}
	res := obj(okResp(t, s.get("search3", "query", "album")), "searchResult3")
	if found := list(res, "album"); len(found) != 1 || found[0].(map[string]any)["id"] != "al-1" {
		t.Errorf("search: %v", res)
	}
}

// Playlist edits count song indexes over the visible entries and keep the entries of a
// switched-off music folder.
func TestPlaylistEditsKeepSwitchedOffEntries(t *testing.T) {
	var db *store.DB
	s := newTestServer(t, func(_ *API, d *store.DB) {
		db = d
		for _, q := range []string{
			`INSERT INTO library_root(id, path, name, enabled) VALUES (2, '/path/to/off', 'off', 0)`,
			`UPDATE track SET root_id = 2 WHERE album_id = 2`,
			`INSERT INTO playlist(id, name, created_at, updated_at) VALUES (1, 'Mix', 0, 0)`,
			`INSERT INTO playlist_item(playlist_id, position, track_id) VALUES (1, 0, 11), (1, 1, 21), (1, 2, 12), (1, 3, 22)`,
		} {
			if _, err := d.W.Exec(q); err != nil {
				t.Fatal(err)
			}
		}
	})
	stored := func() string {
		t.Helper()
		rows, err := db.R.Query(`SELECT track_id FROM playlist_item WHERE playlist_id = 1 ORDER BY position`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				t.Fatal(err)
			}
			out = append(out, fmt.Sprint(id))
		}
		return strings.Join(out, ",")
	}
	entries := func(pl map[string]any) string {
		entries := list(pl, "entry")
		got := make([]string, 0, len(entries))
		for _, e := range entries {
			got = append(got, e.(map[string]any)["id"].(string))
		}
		return strings.Join(got, ",")
	}

	if pl := obj(okResp(t, s.get("getPlaylist", "id", "pl-1")), "playlist"); entries(pl) != "tr-11,tr-12" ||
		pl["songCount"] != 2.0 {
		t.Fatalf("listed: %v", pl)
	}
	okResp(t, s.get("updatePlaylist", "playlistId", "pl-1", "songIndexToRemove", "1", "songIdToAdd", "tr-13"))
	if got := stored(); got != "11,21,22,13" {
		t.Errorf("after updatePlaylist: stored %s", got)
	}
	if r := s.get("updatePlaylist", "playlistId", "pl-1", "songIdToAdd", "tr-23"); errCode(r) != codeGeneric {
		t.Errorf("adding a hidden song: %v", r)
	}
	pl := obj(okResp(t, s.get("createPlaylist", "playlistId", "pl-1", "songId", "tr-13")), "playlist")
	if entries(pl) != "tr-13" {
		t.Errorf("replaced: %v", pl)
	}
	if got := stored(); got != "13,21,22" {
		t.Errorf("after createPlaylist: stored %s", got)
	}
}

// TestMusicFolderID moves album 2 to a second music folder and browses each folder.
func TestMusicFolderID(t *testing.T) {
	s := newTestServer(t, func(_ *API, db *store.DB) {
		for _, q := range []string{
			`INSERT INTO library_root(id, path, name) VALUES (2, '/other', 'other'), (3, '/off', 'off')`,
			`UPDATE library_root SET enabled = 0 WHERE id = 3`,
			`UPDATE track SET root_id = 2 WHERE album_id = 2`,
		} {
			if _, err := db.W.Exec(q); err != nil {
				t.Fatal(err)
			}
		}
	})
	albums := func(params ...string) []any {
		t.Helper()
		return list(
			okResp(t, s.get("getAlbumList2", append([]string{"type", "alphabeticalByName"}, params...)...))["albumList2"],
			"album",
		)
	}
	if got := albums(); len(got) != 2 {
		t.Errorf("all folders: %d albums", len(got))
	}
	for folder, want := range map[string]string{"1": "al-1", "2": "al-2"} {
		got := albums("musicFolderId", folder)
		if len(got) != 1 || got[0].(map[string]any)["id"] != want {
			t.Errorf("folder %s: %v", folder, got)
		}
	}
	// The artist has one album in each folder.
	idx := list(okResp(t, s.get("getArtists", "musicFolderId", "2"))["artists"], "index")
	if ar := list(idx[0], "artist")[0].(map[string]any); ar["albumCount"] != 1.0 {
		t.Errorf("artist in folder 2: %v", ar)
	}
	res := okResp(t, s.get("search3", "query", "", "musicFolderId", "2"))["searchResult3"]
	if songs := list(res, "song"); len(songs) != 3 || songs[0].(map[string]any)["albumId"] != "al-2" {
		t.Errorf("songs in folder 2: %v", songs)
	}
	for _, folder := range []string{"3", "9", "x"} {
		if r := s.get("getAlbumList2", "type", "newest", "musicFolderId", folder); errCode(r) != codeNotFound {
			t.Errorf("folder %s: %v", folder, r)
		}
	}
}
