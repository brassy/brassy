package spotify

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const (
	wPlaylistRoute = "/desktop/spotify/playlists/0000000000000000000004"
	wTrack         = "spotify:track:0000000000000000000001"
	wAlbum         = "spotify:album:0000000000000000000002"
	wArtist        = "spotify:artist:0000000000000000000003"
	wPlaylist      = "spotify:playlist:0000000000000000000004"
	wEpisode       = "spotify:episode:0000000000000000000005"
	wShow          = "spotify:show:0000000000000000000006"
)

// newWriterService is a service signed in with the scopes granted, whose Web API is api.
func newWriterService(t *testing.T, api *fakeSpotify, granted string) *Service {
	t.Helper()
	f := newFakeAccounts(t)
	s, _, _ := newAccountService(t, f, AccountSettings{ClientID: testClientID, Token: validToken(), Scopes: granted})
	s.mu.Lock()
	s.apiBase = api.srv.URL + "/v1"
	s.mu.Unlock()
	return s
}

// writeCalls are the requests the fake got other than the poller's reads of the playback.
func writeCalls(api *fakeSpotify) []fakeRequest {
	var out []fakeRequest
	for _, r := range api.seen() {
		switch r.path {
		case "/v1/me", "/v1/me/player", "/v1/me/player/devices":
		default:
			out = append(out, r)
		}
	}
	return out
}

func allScopes() string { return strings.Join(scopes, " ") }

func TestWritesReachSpotify(t *testing.T) {
	for _, tc := range []struct {
		name, method, path, body string
		answer                   http.HandlerFunc
		status                   int
		want                     fakeRequest
	}{
		{
			"queue", http.MethodPost, "/desktop/spotify/queue", `{"uri":"` + wTrack + `","deviceId":" dev-1 "}`,
			answer(http.StatusNoContent, ""), http.StatusNoContent,
			fakeRequest{method: http.MethodPost, path: "/v1/me/player/queue", query: "device_id=dev-1&uri=" + url.QueryEscape(wTrack)},
		},
		{
			"queue without a device", http.MethodPost, "/desktop/spotify/queue", `{"uri":"` + wEpisode + `"}`,
			answer(http.StatusNoContent, ""), http.StatusNoContent,
			fakeRequest{method: http.MethodPost, path: "/v1/me/player/queue", query: "uri=" + url.QueryEscape(wEpisode)},
		},
		{
			"save", http.MethodPut, "/desktop/spotify/library", `{"uris":["` + wTrack + `","` + wAlbum + `"]}`,
			answer(http.StatusOK, ""), http.StatusNoContent,
			fakeRequest{method: http.MethodPut, path: "/v1/me/library", query: "uris=" + url.QueryEscape(wTrack+","+wAlbum)},
		},
		{
			"save a show", http.MethodPut, "/desktop/spotify/library", `{"uris":["` + wShow + `"]}`,
			answer(http.StatusOK, ""), http.StatusNoContent,
			fakeRequest{method: http.MethodPut, path: "/v1/me/library", query: "uris=" + url.QueryEscape(wShow)},
		},
		{
			"remove a show", http.MethodDelete, "/desktop/spotify/library", `{"uris":["` + wShow + `"]}`,
			answer(http.StatusOK, ""), http.StatusNoContent,
			fakeRequest{method: http.MethodDelete, path: "/v1/me/library", query: "uris=" + url.QueryEscape(wShow)},
		},
		{
			"check a show", http.MethodGet, "/desktop/spotify/library/contains?uris=" + wShow, "",
			answer(http.StatusOK, `[true]`), http.StatusOK,
			fakeRequest{method: http.MethodGet, path: "/v1/me/library/contains", query: "uris=" + url.QueryEscape(wShow)},
		},
		{
			"unsave a legacy playlist URI", http.MethodDelete, "/desktop/spotify/library", `{"uris":["spotify:user:someone:playlist:0000000000000000000004"]}`,
			answer(http.StatusOK, ""), http.StatusNoContent,
			fakeRequest{method: http.MethodDelete, path: "/v1/me/library", query: "uris=" + url.QueryEscape(wPlaylist)},
		},
		{
			"contains", http.MethodGet, "/desktop/spotify/library/contains?uris=" + wTrack + "," + wArtist, "",
			answer(http.StatusOK, `[true,false]`), http.StatusOK,
			fakeRequest{method: http.MethodGet, path: "/v1/me/library/contains", query: "uris=" + url.QueryEscape(wTrack+","+wArtist)},
		},
		{
			"create", http.MethodPost, "/desktop/spotify/playlists", `{"name":"  Road trip "}`,
			answer(http.StatusCreated, `{"uri":"`+wPlaylist+`","name":"Road trip","snapshot_id":"x"}`), http.StatusCreated,
			fakeRequest{method: http.MethodPost, path: "/v1/me/playlists", body: `{"name":"Road trip","public":false}`},
		},
		{
			"create public", http.MethodPost, "/desktop/spotify/playlists", `{"name":"Open","public":true}`,
			answer(http.StatusCreated, `{"uri":"`+wPlaylist+`","name":"Open"}`), http.StatusCreated,
			fakeRequest{method: http.MethodPost, path: "/v1/me/playlists", body: `{"name":"Open","public":true}`},
		},
		{
			"add items", http.MethodPost, "/desktop/spotify/playlists/0000000000000000000004/items", `{"uris":["` + wTrack + `","` + wEpisode + `"]}`,
			answer(http.StatusCreated, `{"snapshot_id":"abc"}`), http.StatusNoContent,
			fakeRequest{method: http.MethodPost, path: "/v1/playlists/0000000000000000000004/items", body: `{"uris":["` + wTrack + `","` + wEpisode + `"]}`},
		},
		{
			"rename", http.MethodPut, wPlaylistRoute, `{"name":"  New name "}`,
			answer(http.StatusOK, ""), http.StatusNoContent,
			fakeRequest{method: http.MethodPut, path: "/v1/playlists/0000000000000000000004", body: `{"name":"New name"}`},
		},
		{
			"clear the description", http.MethodPut, wPlaylistRoute, `{"description":""}`,
			answer(http.StatusOK, ""), http.StatusNoContent,
			fakeRequest{method: http.MethodPut, path: "/v1/playlists/0000000000000000000004", body: `{"description":""}`},
		},
		{
			"make private", http.MethodPut, wPlaylistRoute, `{"public":false}`,
			answer(http.StatusOK, ""), http.StatusNoContent,
			fakeRequest{method: http.MethodPut, path: "/v1/playlists/0000000000000000000004", body: `{"public":false}`},
		},
		{
			"remove items", http.MethodDelete, wPlaylistRoute + "/items", `{"uris":["` + wTrack + `","` + wEpisode + `"],"snapshotId":" s1 "}`,
			answer(http.StatusOK, `{"snapshot_id":"s2"}`), http.StatusOK,
			fakeRequest{method: http.MethodDelete, path: "/v1/playlists/0000000000000000000004/items", body: `{"items":[{"uri":"` + wTrack + `"},{"uri":"` + wEpisode + `"}],"snapshot_id":"s1"}`},
		},
		{
			"remove items without a snapshot", http.MethodDelete, wPlaylistRoute + "/items", `{"uris":["` + wTrack + `"]}`,
			answer(http.StatusOK, `{"snapshot_id":"s2"}`), http.StatusOK,
			fakeRequest{method: http.MethodDelete, path: "/v1/playlists/0000000000000000000004/items", body: `{"items":[{"uri":"` + wTrack + `"}]}`},
		},
		{
			"reorder", http.MethodPut, wPlaylistRoute + "/items", `{"rangeStart":3,"insertBefore":0,"snapshotId":"s1"}`,
			answer(http.StatusOK, `{"snapshot_id":"s2"}`), http.StatusOK,
			fakeRequest{method: http.MethodPut, path: "/v1/playlists/0000000000000000000004/items", body: `{"range_start":3,"insert_before":0,"snapshot_id":"s1"}`},
		},
		{
			"reorder a range", http.MethodPut, wPlaylistRoute + "/items", `{"rangeStart":0,"insertBefore":9,"rangeLength":2}`,
			answer(http.StatusOK, `{"snapshot_id":"s2"}`), http.StatusOK,
			fakeRequest{method: http.MethodPut, path: "/v1/playlists/0000000000000000000004/items", body: `{"range_start":0,"insert_before":9,"range_length":2}`},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := newFakeSpotify(t, tc.answer)
			s := newWriterService(t, api, allScopes())
			r := call(t, s, tc.method, tc.path, tc.body)
			if r.status != tc.status {
				t.Fatalf("status %d (%s), want %d", r.status, r.body, tc.status)
			}
			got := writeCalls(api)
			if len(got) != 1 {
				t.Fatalf("Web API calls %+v, want one", got)
			}
			g := got[0]
			g.auth = ""
			if !reflect.DeepEqual(g, tc.want) {
				t.Errorf("Web API call %+v, want %+v", g, tc.want)
			}
		})
	}
}

func TestWriteAnswers(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusCreated, `{"uri":"`+wPlaylist+`","name":"Road trip"}`))
	s := newWriterService(t, api, allScopes())
	r := call(t, s, http.MethodPost, "/desktop/spotify/playlists", `{"name":"Road trip"}`)
	var pl PlaylistRef
	decode(t, r, &pl)
	if pl != (PlaylistRef{URI: wPlaylist, Name: "Road trip"}) {
		t.Errorf("created %+v, want the answered playlist", pl)
	}

	api.setHandle(answer(http.StatusOK, `[false,true]`))
	r = call(t, s, http.MethodGet, "/desktop/spotify/library/contains?uris="+wTrack+","+wAlbum, "")
	var c containsView
	decode(t, r, &c)
	if !reflect.DeepEqual(c.Saved, []bool{false, true}) || r.header.Get("Cache-Control") != "no-store" {
		t.Errorf("contains %+v, Cache-Control %q; want [false true] and no-store", c, r.header.Get("Cache-Control"))
	}

	api.setHandle(answer(http.StatusOK, `[true]`))
	if r := call(
		t,
		s,
		http.MethodGet,
		"/desktop/spotify/library/contains?uris="+wTrack+","+wAlbum,
		"",
	); r.status != http.StatusBadGateway {
		t.Errorf("contains with too few answers: status %d, want 502", r.status)
	}
}

func TestPlaylistEditAnswers(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusOK, `{"snapshot_id":"s2"}`))
	s := newWriterService(t, api, allScopes())
	for _, tc := range []struct{ method, body string }{
		{http.MethodDelete, `{"uris":["` + wTrack + `"]}`},
		{http.MethodPut, `{"rangeStart":0,"insertBefore":2}`},
	} {
		r := call(t, s, tc.method, wPlaylistRoute+"/items", tc.body)
		var got snapshotView
		decode(t, r, &got)
		if r.status != http.StatusOK || got.SnapshotID != "s2" || r.header.Get("Cache-Control") != "no-store" {
			t.Errorf(
				"%s: status %d, %+v, Cache-Control %q; want 200, s2 and no-store",
				tc.method,
				r.status,
				got,
				r.header.Get("Cache-Control"),
			)
		}
	}
}

func TestStaleSnapshotAnswers409(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusConflict} {
		api := newFakeSpotify(t, answer(status, `{"error":{"status":0,"message":"Invalid snapshot"}}`))
		s := newWriterService(t, api, allScopes())
		for _, tc := range []struct{ method, body string }{
			{http.MethodDelete, `{"uris":["` + wTrack + `"],"snapshotId":"old"}`},
			{http.MethodPut, `{"rangeStart":0,"insertBefore":2,"snapshotId":"old"}`},
		} {
			r := call(t, s, tc.method, wPlaylistRoute+"/items", tc.body)
			if r.status != http.StatusConflict || !strings.Contains(r.body, "The playlist changed, reload") {
				t.Errorf(
					"%s answered %d by Spotify: status %d %q, want 409 and the reload text",
					tc.method,
					status,
					r.status,
					r.body,
				)
			}
		}
	}
	// Without a snapshot id the refusal is no sign of a stale list.
	api := newFakeSpotify(t, answer(http.StatusBadRequest, ""))
	s := newWriterService(t, api, allScopes())
	if r := call(
		t,
		s,
		http.MethodDelete,
		wPlaylistRoute+"/items",
		`{"uris":["`+wTrack+`"]}`,
	); r.status != http.StatusBadGateway {
		t.Errorf("400 without a snapshot id: status %d, want 502", r.status)
	}
}

func TestPlaylistContextRouteAnswersItsSettings(t *testing.T) {
	api := newFakeSpotify(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/playlists/0000000000000000000004" {
			answer(http.StatusOK, `{"name":"Mix","description":"Road songs","snapshot_id":"snap-1","public":true,
				"collaborative":true,"owner":{"id":"user-1"},"items":{"total":1}}`)(w, r)
			return
		}
		answer(http.StatusOK, `{"items":[{"item":{"uri":"`+wTrack+`","name":"T"}}],"next":null,"total":1}`)(w, r)
	})
	s := newWriterService(t, api, allScopes())
	r := call(t, s, http.MethodGet, "/desktop/spotify/context?uri="+wPlaylist, "")
	var got map[string]any
	decode(t, r, &got)
	want := map[string]any{
		"snapshotId":    "snap-1",
		"description":   "Road songs",
		"public":        true,
		"collaborative": true,
		"complete":      true,
		"ownerId":       "user-1",
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v in %s, want %v", k, got[k], r.body, v)
		}
	}
}

func TestWritesRefuseBadRequests(t *testing.T) {
	many := func(n int) string {
		return `"` + strings.TrimSuffix(strings.Repeat(wTrack+`","`, n), `,"`)
	}
	for _, tc := range []struct{ name, method, path, body string }{
		{"queue: an album", http.MethodPost, "/desktop/spotify/queue", `{"uri":"` + wAlbum + `"}`},
		{"queue: a local file", http.MethodPost, "/desktop/spotify/queue", `{"uri":"spotify:local:a:b:c:1"}`},
		{"queue: no uri", http.MethodPost, "/desktop/spotify/queue", `{}`},
		{"library: no uris", http.MethodPut, "/desktop/spotify/library", `{"uris":[]}`},
		{"library: Liked Songs", http.MethodPut, "/desktop/spotify/library", `{"uris":["spotify:user:someone:collection"]}`},
		{"library: an episode", http.MethodDelete, "/desktop/spotify/library", `{"uris":["` + wEpisode + `"]}`},
		{"library: a bad id", http.MethodPut, "/desktop/spotify/library", `{"uris":["spotify:track:not an id"]}`},
		{"library: 41 uris", http.MethodPut, "/desktop/spotify/library", `{"uris":[` + many(41) + `]}`},
		{"contains: no uris", http.MethodGet, "/desktop/spotify/library/contains", ""},
		{"contains: a trailing comma", http.MethodGet, "/desktop/spotify/library/contains?uris=" + wTrack + ",", ""},
		{"create: a blank name", http.MethodPost, "/desktop/spotify/playlists", `{"name":"   "}`},
		{"create: a 101 character name", http.MethodPost, "/desktop/spotify/playlists", `{"name":"` + strings.Repeat("é", 101) + `"}`},
		{"items: an album", http.MethodPost, "/desktop/spotify/playlists/0000000000000000000004/items", `{"uris":["` + wAlbum + `"]}`},
		{"items: 101 uris", http.MethodPost, "/desktop/spotify/playlists/0000000000000000000004/items", `{"uris":[` + many(101) + `]}`},
		{"update: no field", http.MethodPut, wPlaylistRoute, `{}`},
		{"update: a blank name", http.MethodPut, wPlaylistRoute, `{"name":"  "}`},
		{"update: a 101 character name", http.MethodPut, wPlaylistRoute, `{"name":"` + strings.Repeat("é", 101) + `"}`},
		{"update: a bad id", http.MethodPut, "/desktop/spotify/playlists/a%20b", `{"name":"x"}`},
		{"remove: no uris", http.MethodDelete, wPlaylistRoute + "/items", `{"uris":[]}`},
		{"remove: an album", http.MethodDelete, wPlaylistRoute + "/items", `{"uris":["` + wAlbum + `"]}`},
		{"remove: 101 uris", http.MethodDelete, wPlaylistRoute + "/items", `{"uris":[` + many(101) + `]}`},
		{"remove: a bad id", http.MethodDelete, "/desktop/spotify/playlists/a%20b/items", `{"uris":["` + wTrack + `"]}`},
		{"reorder: no positions", http.MethodPut, wPlaylistRoute + "/items", `{}`},
		{"reorder: no insertBefore", http.MethodPut, wPlaylistRoute + "/items", `{"rangeStart":1}`},
		{"reorder: a negative position", http.MethodPut, wPlaylistRoute + "/items", `{"rangeStart":-1,"insertBefore":0}`},
		{"reorder: a negative length", http.MethodPut, wPlaylistRoute + "/items", `{"rangeStart":0,"insertBefore":2,"rangeLength":-1}`},
		{"reorder: a bad id", http.MethodPut, "/desktop/spotify/playlists/a%20b/items", `{"rangeStart":0,"insertBefore":2}`},
		{"items: a bad playlist id", http.MethodPost, "/desktop/spotify/playlists/a%20b/items", `{"uris":["` + wTrack + `"]}`},
		{"cover: a bad id", http.MethodPut, "/desktop/spotify/playlists/a%20b/image", coverBody(testJPEG)},
		{"cover: none", http.MethodPut, wPlaylistRoute + "/image", `{}`},
		{"cover: not base64", http.MethodPut, wPlaylistRoute + "/image", `{"jpegBase64":"not base64!"}`},
		{"cover: a PNG", http.MethodPut, wPlaylistRoute + "/image", coverBody("\x89PNG\r\n\x1a\n")},
		{"cover: over 262,144 characters", http.MethodPut, wPlaylistRoute + "/image", `{"jpegBase64":"` + base64.StdEncoding.EncodeToString([]byte(testJPEG+strings.Repeat("x", maxCoverBase64*3/4))) + `"}`},
		{"cover: a body over the route's cap", http.MethodPut, wPlaylistRoute + "/image", strings.TrimSuffix(coverBody(testJPEG), "}") + strings.Repeat(" ", 300<<10) + "}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := newFakeSpotify(t, answer(http.StatusNoContent, ""))
			s := newWriterService(t, api, allScopes())
			if r := call(t, s, tc.method, tc.path, tc.body); r.status != http.StatusBadRequest {
				t.Errorf("status %d (%s), want 400", r.status, r.body)
			}
			if got := writeCalls(api); len(got) != 0 {
				t.Errorf("Web API calls %+v, want none", got)
			}
		})
	}
	// The limits themselves are accepted.
	api := newFakeSpotify(t, answer(http.StatusOK, ""))
	s := newWriterService(t, api, allScopes())
	if r := call(
		t,
		s,
		http.MethodPut,
		"/desktop/spotify/library",
		`{"uris":[`+many(40)+`]}`,
	); r.status != http.StatusNoContent {
		t.Errorf("40 uris: status %d (%s), want 204", r.status, r.body)
	}
	if r := call(
		t,
		s,
		http.MethodPost,
		"/desktop/spotify/playlists",
		`{"name":"`+strings.Repeat("é", 100)+`"}`,
	); r.status == http.StatusBadRequest {
		t.Errorf("a 100 character name: status %d, want it accepted", r.status)
	}
}

func TestWritesNeedAnAccount(t *testing.T) {
	s, _ := newService(t, Settings{})
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPost, "/desktop/spotify/queue", `{"uri":"` + wTrack + `"}`},
		{http.MethodPut, "/desktop/spotify/library", `{"uris":["` + wTrack + `"]}`},
		{http.MethodGet, "/desktop/spotify/library/contains?uris=" + wTrack, ""},
		{http.MethodPost, "/desktop/spotify/playlists", `{"name":"x"}`},
		{http.MethodPost, "/desktop/spotify/playlists/0000000000000000000004/items", `{"uris":["` + wTrack + `"]}`},
		{http.MethodPut, wPlaylistRoute, `{"name":"x"}`},
		{http.MethodDelete, wPlaylistRoute + "/items", `{"uris":["` + wTrack + `"]}`},
		{http.MethodPut, wPlaylistRoute + "/items", `{"rangeStart":0,"insertBefore":2}`},
	} {
		if r := call(t, s, tc.method, tc.path, tc.body); r.status != http.StatusConflict {
			t.Errorf("%s %s: status %d, want 409", tc.method, tc.path, r.status)
		}
	}
}

func TestWritesAskToReconnectWithoutTheirScope(t *testing.T) {
	without := func(drop ...string) string {
		return strings.Join(filterOut(scopes, drop), " ")
	}
	for _, tc := range []struct {
		name, method, path, body, granted string
		wantCall                          bool
	}{
		{
			"queue needs no new scope", http.MethodPost, "/desktop/spotify/queue", `{"uri":"` + wTrack + `"}`,
			without("playlist-modify-public", "playlist-modify-private", "user-library-modify", "user-follow-modify", "user-follow-read"), true,
		},
		{"save a track", http.MethodPut, "/desktop/spotify/library", `{"uris":["` + wTrack + `"]}`, without("user-library-modify"), false},
		{"follow an artist", http.MethodPut, "/desktop/spotify/library", `{"uris":["` + wArtist + `"]}`, without("user-follow-modify"), false},
		{"follow a playlist", http.MethodDelete, "/desktop/spotify/library", `{"uris":["` + wPlaylist + `"]}`, without("playlist-modify-public"), false},
		{"a mix needs both", http.MethodPut, "/desktop/spotify/library", `{"uris":["` + wTrack + `","` + wArtist + `"]}`, without("user-follow-modify"), false},
		{"check an artist", http.MethodGet, "/desktop/spotify/library/contains?uris=" + wArtist, "", without("user-follow-read"), false},
		{"check a track", http.MethodGet, "/desktop/spotify/library/contains?uris=" + wTrack, "", without("user-library-read"), false},
		{"create", http.MethodPost, "/desktop/spotify/playlists", `{"name":"x"}`, without("playlist-modify-private"), false},
		{"add items", http.MethodPost, "/desktop/spotify/playlists/0000000000000000000004/items", `{"uris":["` + wTrack + `"]}`, without("playlist-modify-public"), false},
		{"rename", http.MethodPut, wPlaylistRoute, `{"name":"x"}`, without("playlist-modify-private"), false},
		{"remove items", http.MethodDelete, wPlaylistRoute + "/items", `{"uris":["` + wTrack + `"]}`, without("playlist-modify-public"), false},
		{"reorder", http.MethodPut, wPlaylistRoute + "/items", `{"rangeStart":0,"insertBefore":2}`, without("playlist-modify-private"), false},
		{"cover", http.MethodPut, wPlaylistRoute + "/image", coverBody(testJPEG), without("ugc-image-upload"), false},
		{"cover needs the playlist scopes too", http.MethodPut, wPlaylistRoute + "/image", coverBody(testJPEG), without("playlist-modify-public"), false},
		{"a sign-in that kept no scopes", http.MethodPut, "/desktop/spotify/library", `{"uris":["` + wTrack + `"]}`, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := newFakeSpotify(t, answer(http.StatusNoContent, ""))
			s := newWriterService(t, api, tc.granted)
			r := call(t, s, tc.method, tc.path, tc.body)
			if tc.wantCall {
				if r.status != http.StatusNoContent || len(writeCalls(api)) != 1 {
					t.Errorf("status %d, %d calls; want 204 and one call", r.status, len(writeCalls(api)))
				}
				return
			}
			if r.status != http.StatusConflict || !strings.Contains(r.body, "Reconnect Spotify to allow this") {
				t.Errorf("status %d %q, want 409 and the reconnect text", r.status, r.body)
			}
			if got := writeCalls(api); len(got) != 0 {
				t.Errorf("Web API calls %+v, want none", got)
			}
		})
	}
}

// testJPEG is the start of a JPEG: the magic a cover is checked for, and a little more.
const testJPEG = "\xFF\xD8\xFF\xE0 not a whole picture"

// coverBody is the body of a cover upload of img.
func coverBody(img string) string {
	return `{"jpegBase64":"` + base64.StdEncoding.EncodeToString([]byte(img)) + `"}`
}

func TestPlaylistCoverUpload(t *testing.T) {
	types := make(chan string, 1)
	api := newFakeSpotify(t, func(w http.ResponseWriter, r *http.Request) {
		types <- r.Header.Get("Content-Type")
		w.WriteHeader(http.StatusAccepted)
	})
	s := newWriterService(t, api, allScopes())
	// A cover with a line break, as some encoders wrap base64, goes out without it.
	enc := base64.StdEncoding.EncodeToString([]byte(testJPEG))
	r := call(t, s, http.MethodPut, wPlaylistRoute+"/image", `{"jpegBase64":"`+enc[:8]+`\r\n`+enc[8:]+`"}`)
	if r.status != http.StatusNoContent {
		t.Fatalf("status %d (%s), want 204", r.status, r.body)
	}
	got := writeCalls(api)
	if len(got) != 1 {
		t.Fatalf("Web API calls %+v, want one", got)
	}
	want := fakeRequest{method: http.MethodPut, path: "/v1/playlists/0000000000000000000004/images", body: enc}
	if g := got[0]; g.method != want.method || g.path != want.path || g.body != want.body {
		t.Errorf("Web API call %+v, want %+v", g, want)
	}
	if ct := <-types; ct != "image/jpeg" {
		t.Errorf("Content-Type %q, want image/jpeg", ct)
	}

	// The limit itself is accepted.
	api.setHandle(answer(http.StatusAccepted, ""))
	limit := base64.StdEncoding.EncodeToString([]byte(testJPEG + strings.Repeat("x", maxCoverBase64*3/4-len(testJPEG))))
	if len(limit) != maxCoverBase64 {
		t.Fatalf("the test cover is %d characters, want %d", len(limit), maxCoverBase64)
	}
	if r := call(
		t,
		s,
		http.MethodPut,
		wPlaylistRoute+"/image",
		`{"jpegBase64":"`+limit+`"}`,
	); r.status != http.StatusNoContent {
		t.Errorf("a cover of %d characters: status %d (%s), want 204", maxCoverBase64, r.status, r.body)
	}

	// Spotify's refusals answer as other writes do.
	for _, tc := range []struct{ spotify, want int }{
		{http.StatusForbidden, http.StatusForbidden},
		{http.StatusBadRequest, http.StatusBadGateway},
		{http.StatusNotFound, http.StatusBadGateway},
		{http.StatusRequestEntityTooLarge, http.StatusBadGateway},
	} {
		api.setHandle(answer(tc.spotify, ""))
		if r := call(t, s, http.MethodPut, wPlaylistRoute+"/image", coverBody(testJPEG)); r.status != tc.want {
			t.Errorf("Spotify's %d: status %d, want %d", tc.spotify, r.status, tc.want)
		}
	}
}

func filterOut(list, drop []string) []string {
	var out []string
	for _, s := range list {
		if !slices.Contains(drop, s) {
			out = append(out, s)
		}
	}
	return out
}

func TestWritesHonourTheHoldOff(t *testing.T) {
	api := newFakeSpotify(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	s := newWriterService(t, api, allScopes())
	r := call(t, s, http.MethodPost, "/desktop/spotify/queue", `{"uri":"`+wTrack+`"}`)
	if r.status != http.StatusTooManyRequests || r.header.Get("Retry-After") != "30" {
		t.Fatalf("queue: status %d, Retry-After %q; want 429 and 30", r.status, r.header.Get("Retry-After"))
	}
	before := len(api.seen())
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPost, "/desktop/spotify/queue", `{"uri":"` + wTrack + `"}`},
		{http.MethodPut, "/desktop/spotify/library", `{"uris":["` + wTrack + `"]}`},
		{http.MethodGet, "/desktop/spotify/library/contains?uris=" + wTrack, ""},
		{http.MethodPost, "/desktop/spotify/playlists", `{"name":"x"}`},
		{http.MethodPost, "/desktop/spotify/playlists/0000000000000000000004/items", `{"uris":["` + wTrack + `"]}`},
		{http.MethodPut, wPlaylistRoute, `{"name":"x"}`},
		{http.MethodDelete, wPlaylistRoute + "/items", `{"uris":["` + wTrack + `"]}`},
		{http.MethodPut, wPlaylistRoute + "/items", `{"rangeStart":0,"insertBefore":2}`},
	} {
		r := call(t, s, tc.method, tc.path, tc.body)
		if r.status != http.StatusTooManyRequests || r.header.Get("Retry-After") == "" {
			t.Errorf(
				"%s %s: status %d, Retry-After %q; want 429 with Retry-After",
				tc.method,
				tc.path,
				r.status,
				r.header.Get("Retry-After"),
			)
		}
	}
	if got := len(api.seen()); got != before {
		t.Errorf("%d more Web API requests during the hold-off, want none", got-before)
	}
}

func TestWriteErrorsFromSpotify(t *testing.T) {
	const body = `{"uris":["` + wTrack + `"]}`
	api := newFakeSpotify(t, answer(http.StatusForbidden, `{"error":{"status":403,"message":"Forbidden"}}`))
	s := newWriterService(t, api, allScopes())
	if r := call(t, s, http.MethodPut, "/desktop/spotify/library", body); r.status != http.StatusForbidden {
		t.Errorf("403: status %d, want 403", r.status)
	}
	api.setHandle(answer(http.StatusInternalServerError, ""))
	if r := call(t, s, http.MethodPut, "/desktop/spotify/library", body); r.status != http.StatusBadGateway {
		t.Errorf("500: status %d, want 502", r.status)
	}
	api.setHandle(answer(http.StatusUnauthorized, `{"error":{"status":401}}`))
	if r := call(t, s, http.MethodPut, "/desktop/spotify/library", body); r.status != http.StatusConflict {
		t.Errorf("401: status %d, want 409", r.status)
	}
	if _, err := s.TokenSource(); err == nil {
		t.Error("the refused token is still kept, want it dropped")
	}
}

func TestParseItemURI(t *testing.T) {
	for _, tc := range []struct {
		uri   string
		kinds []string
		want  string
	}{
		{wTrack, []string{"track"}, wTrack},
		{wTrack, []string{"album"}, ""},
		{wEpisode, []string{"track", "episode"}, wEpisode},
		{wShow, libraryKinds, wShow},
		{wShow, []string{"track", "episode"}, ""},
		{"spotify:show:../me", libraryKinds, ""},
		{wPlaylist, libraryKinds, wPlaylist},
		{"spotify:user:someone:playlist:0000000000000000000004", []string{"playlist"}, wPlaylist},
		{"spotify:user:someone:playlist:0000000000000000000004", []string{"track"}, ""},
		{"spotify:user:someone:collection", libraryKinds, ""},
		{"spotify:user:someone:collection", []string{"collection"}, ""},
		{"spotify:local:artist:album:title:100", []string{"track"}, ""},
		{"spotify:track:", []string{"track"}, ""},
		{"spotify:track:a-b", []string{"track"}, ""},
		{"spotify:track:abc:def", []string{"track"}, ""},
		{"track:abc", []string{"track"}, ""},
		{"", []string{"track"}, ""},
	} {
		ref, ok := parseItemURI(tc.uri, tc.kinds...)
		if got := ref.uri(); ok != (tc.want != "") || (ok && got != tc.want) {
			t.Errorf("parseItemURI(%q, %v) = %q, %v; want %q", tc.uri, tc.kinds, got, ok, tc.want)
		}
	}
}

func TestPlaylistsListMarksWritable(t *testing.T) {
	api := newFakeSpotify(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/me":
			answer(http.StatusOK, `{"id":"user-1","display_name":"Me"}`)(w, r)
		case "/v1/me/playlists":
			answer(http.StatusOK, `{"total":3,"items":[
				{"uri":"spotify:playlist:0000000000000000000001","name":"Mine","owner":{"id":"user-1"}},
				{"uri":"spotify:playlist:0000000000000000000002","name":"Theirs","owner":{"id":"user-2"}},
				{"uri":"spotify:playlist:0000000000000000000003","name":"Shared","collaborative":true,"owner":{"id":"user-2"}}]}`)(w, r)
		default:
			answer(http.StatusNoContent, "")(w, r)
		}
	})
	s := newWriterService(t, api, allScopes())
	r := call(t, s, http.MethodGet, "/desktop/spotify/playlists", "")
	var page Page[PlaylistSummary]
	decode(t, r, &page)
	got := make([]bool, 0, len(page.Items))
	for _, p := range page.Items {
		got = append(got, p.Writable)
	}
	if !reflect.DeepEqual(got, []bool{true, false, true}) {
		t.Errorf("writable %v (%s), want [true false true]", got, r.body)
	}
	if !strings.Contains(r.body, `"ownerId":"user-2"`) {
		t.Errorf("playlists %s, want ownerId", r.body)
	}
}

func TestMeKeepsTheAccountID(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusOK, `{"id":"user-1","display_name":"Me"}`))
	s := newWriterService(t, api, allScopes())
	u, err := mustAPI(t, s).Me(t.Context())
	if err != nil || u.ID != "user-1" || u.Name != "Me" {
		t.Errorf("Me = %+v, %v; want the id and the name", u, err)
	}
	if b, _ := json.Marshal(u); strings.Contains(string(b), "user-1") {
		t.Errorf("user serialised as %s, want no id", b)
	}
}
