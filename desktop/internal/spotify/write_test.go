package spotify

import (
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const (
	wTrack    = "spotify:track:0000000000000000000001"
	wAlbum    = "spotify:album:0000000000000000000002"
	wArtist   = "spotify:artist:0000000000000000000003"
	wPlaylist = "spotify:playlist:0000000000000000000004"
	wEpisode  = "spotify:episode:0000000000000000000005"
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
		{"queue", http.MethodPost, "/desktop/spotify/queue", `{"uri":"` + wTrack + `","deviceId":" dev-1 "}`,
			answer(http.StatusNoContent, ""), http.StatusNoContent,
			fakeRequest{method: http.MethodPost, path: "/v1/me/player/queue", query: "device_id=dev-1&uri=" + url.QueryEscape(wTrack)}},
		{"queue without a device", http.MethodPost, "/desktop/spotify/queue", `{"uri":"` + wEpisode + `"}`,
			answer(http.StatusNoContent, ""), http.StatusNoContent,
			fakeRequest{method: http.MethodPost, path: "/v1/me/player/queue", query: "uri=" + url.QueryEscape(wEpisode)}},
		{"save", http.MethodPut, "/desktop/spotify/library", `{"uris":["` + wTrack + `","` + wAlbum + `"]}`,
			answer(http.StatusOK, ""), http.StatusNoContent,
			fakeRequest{method: http.MethodPut, path: "/v1/me/library", query: "uris=" + url.QueryEscape(wTrack+","+wAlbum)}},
		{"unsave a legacy playlist URI", http.MethodDelete, "/desktop/spotify/library", `{"uris":["spotify:user:someone:playlist:0000000000000000000004"]}`,
			answer(http.StatusOK, ""), http.StatusNoContent,
			fakeRequest{method: http.MethodDelete, path: "/v1/me/library", query: "uris=" + url.QueryEscape(wPlaylist)}},
		{"contains", http.MethodGet, "/desktop/spotify/library/contains?uris=" + wTrack + "," + wArtist, "",
			answer(http.StatusOK, `[true,false]`), http.StatusOK,
			fakeRequest{method: http.MethodGet, path: "/v1/me/library/contains", query: "uris=" + url.QueryEscape(wTrack+","+wArtist)}},
		{"create", http.MethodPost, "/desktop/spotify/playlists", `{"name":"  Road trip "}`,
			answer(http.StatusCreated, `{"uri":"`+wPlaylist+`","name":"Road trip","snapshot_id":"x"}`), http.StatusCreated,
			fakeRequest{method: http.MethodPost, path: "/v1/me/playlists", body: `{"name":"Road trip","public":false}`}},
		{"create public", http.MethodPost, "/desktop/spotify/playlists", `{"name":"Open","public":true}`,
			answer(http.StatusCreated, `{"uri":"`+wPlaylist+`","name":"Open"}`), http.StatusCreated,
			fakeRequest{method: http.MethodPost, path: "/v1/me/playlists", body: `{"name":"Open","public":true}`}},
		{"add items", http.MethodPost, "/desktop/spotify/playlists/0000000000000000000004/items", `{"uris":["` + wTrack + `","` + wEpisode + `"]}`,
			answer(http.StatusCreated, `{"snapshot_id":"abc"}`), http.StatusNoContent,
			fakeRequest{method: http.MethodPost, path: "/v1/playlists/0000000000000000000004/items", body: `{"uris":["` + wTrack + `","` + wEpisode + `"]}`}},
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
	if r := call(t, s, http.MethodGet, "/desktop/spotify/library/contains?uris="+wTrack+","+wAlbum, ""); r.status != http.StatusBadGateway {
		t.Errorf("contains with too few answers: status %d, want 502", r.status)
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
		{"items: a bad playlist id", http.MethodPost, "/desktop/spotify/playlists/a%20b/items", `{"uris":["` + wTrack + `"]}`},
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
	if r := call(t, s, http.MethodPut, "/desktop/spotify/library", `{"uris":[`+many(40)+`]}`); r.status != http.StatusNoContent {
		t.Errorf("40 uris: status %d (%s), want 204", r.status, r.body)
	}
	if r := call(t, s, http.MethodPost, "/desktop/spotify/playlists", `{"name":"`+strings.Repeat("é", 100)+`"}`); r.status == http.StatusBadRequest {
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
		{"queue needs no new scope", http.MethodPost, "/desktop/spotify/queue", `{"uri":"` + wTrack + `"}`,
			without("playlist-modify-public", "playlist-modify-private", "user-library-modify", "user-follow-modify", "user-follow-read"), true},
		{"save a track", http.MethodPut, "/desktop/spotify/library", `{"uris":["` + wTrack + `"]}`, without("user-library-modify"), false},
		{"follow an artist", http.MethodPut, "/desktop/spotify/library", `{"uris":["` + wArtist + `"]}`, without("user-follow-modify"), false},
		{"follow a playlist", http.MethodDelete, "/desktop/spotify/library", `{"uris":["` + wPlaylist + `"]}`, without("playlist-modify-public"), false},
		{"a mix needs both", http.MethodPut, "/desktop/spotify/library", `{"uris":["` + wTrack + `","` + wArtist + `"]}`, without("user-follow-modify"), false},
		{"check an artist", http.MethodGet, "/desktop/spotify/library/contains?uris=" + wArtist, "", without("user-follow-read"), false},
		{"check a track", http.MethodGet, "/desktop/spotify/library/contains?uris=" + wTrack, "", without("user-library-read"), false},
		{"create", http.MethodPost, "/desktop/spotify/playlists", `{"name":"x"}`, without("playlist-modify-private"), false},
		{"add items", http.MethodPost, "/desktop/spotify/playlists/0000000000000000000004/items", `{"uris":["` + wTrack + `"]}`, without("playlist-modify-public"), false},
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
	} {
		r := call(t, s, tc.method, tc.path, tc.body)
		if r.status != http.StatusTooManyRequests || r.header.Get("Retry-After") == "" {
			t.Errorf("%s %s: status %d, Retry-After %q; want 429 with Retry-After", tc.method, tc.path, r.status, r.header.Get("Retry-After"))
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
	var got []bool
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
