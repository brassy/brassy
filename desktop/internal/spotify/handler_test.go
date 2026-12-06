package spotify

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/oauth2"

	"github.com/tallica/music-server/desktop/internal/soloist"
)

const testDeviceName = "Test Mac"

// newService starts a service on the given saved settings (none when the mode is empty), stopped
// at the end of the test.
func newService(t *testing.T, saved Settings) (*Service, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, SettingsFile)
	if saved.Soloist.Mode != "" {
		if err := saved.Save(path, testSecretsKey); err != nil {
			t.Fatal(err)
		}
	}
	s, err := New(context.Background(), Options{
		SettingsPath:      path,
		DataDir:           filepath.Join(dir, "soloist"),
		DefaultDeviceName: testDeviceName,
		SecretsKey:        testSecretsKey,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Stop)
	return s, path
}

type response struct {
	status int
	header http.Header
	body   string
}

func call(t *testing.T, h http.Handler, method, path, body string) response {
	t.Helper()
	return callAs(t, h, method, path, body, "application/json")
}

func callAs(t *testing.T, h http.Handler, method, path, body, contentType string) response {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return response{rec.Code, rec.Header(), rec.Body.String()}
}

func decode(t *testing.T, r response, v any) {
	t.Helper()
	if err := json.Unmarshal([]byte(r.body), v); err != nil {
		t.Fatalf("decode %q: %v", r.body, err)
	}
}

func TestChangesTakeJSONOnly(t *testing.T) {
	s, _ := newService(t, Settings{})
	for _, path := range []string{"/desktop/spotify/settings", "/desktop/spotify/soloist"} {
		method := http.MethodPost
		if strings.HasSuffix(path, "/settings") {
			method = http.MethodPut
		}
		for _, ct := range []string{"", "text/plain", "application/x-www-form-urlencoded", "multipart/form-data; boundary=x"} {
			req := httptest.NewRequest(method, path, strings.NewReader(`{"soloist":{"mode":"off"},"command":"pause"}`))
			if ct != "" {
				req.Header.Set("Content-Type", ct)
			}
			rec := httptest.NewRecorder()
			s.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnsupportedMediaType {
				t.Errorf("%s %s as %q: status %d, want 415", method, path, ct, rec.Code)
			}
		}
	}
}

func TestRoutesAndMethods(t *testing.T) {
	s, _ := newService(t, Settings{})
	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{http.MethodGet, "/desktop/spotify/state", http.StatusOK},
		{http.MethodPost, "/desktop/spotify/state", http.StatusMethodNotAllowed},
		{http.MethodGet, "/desktop/spotify/settings", http.StatusOK},
		{http.MethodDelete, "/desktop/spotify/settings", http.StatusMethodNotAllowed},
		{http.MethodGet, "/desktop/spotify/soloist", http.StatusMethodNotAllowed},
		{http.MethodPost, "/desktop/spotify/search", http.StatusMethodNotAllowed},
		{http.MethodGet, "/desktop/spotify/nothing", http.StatusNotFound},
	} {
		r := call(t, s, tc.method, tc.path, "")
		if r.status != tc.want {
			t.Errorf("%s %s: status %d, want %d", tc.method, tc.path, r.status, tc.want)
		}
		if r.status == http.StatusOK && r.header.Get("Cache-Control") != "no-store" {
			t.Errorf("%s %s: Cache-Control %q, want no-store", tc.method, tc.path, r.header.Get("Cache-Control"))
		}
	}
}

func TestQueueRoute(t *testing.T) {
	s, _ := newService(t, Settings{})
	if r := call(t, s, http.MethodGet, "/desktop/spotify/queue", ""); r.status != http.StatusConflict {
		t.Errorf("queue without an account: status %d, want 409", r.status)
	}

	api := newFakeSpotify(t, answer(http.StatusOK, `{"currently_playing": null, "queue": [
		{"uri": "spotify:track:0000000000000000000001", "name": "Next", "artists": [{"name": "A"}]}]}`))
	s, _, _ = newConnectedService(t, validToken(), api)
	r := call(t, s, http.MethodGet, "/desktop/spotify/queue", "")
	if r.status != http.StatusOK || r.header.Get("Cache-Control") != "no-store" {
		t.Fatalf("queue: status %d, Cache-Control %q; want 200 and no-store", r.status, r.header.Get("Cache-Control"))
	}
	var got queueView
	decode(t, r, &got)
	want := queueView{Tracks: []Track{{URI: "spotify:track:0000000000000000000001", Name: "Next", Artists: []string{"A"}, ArtistURIs: []string{""}}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("queue %+v, want %+v", got, want)
	}

	api.setHandle(answer(http.StatusNoContent, ""))
	if r := call(t, s, http.MethodGet, "/desktop/spotify/queue", ""); r.body != "{\"tracks\":[]}\n" {
		t.Errorf("queue with nothing playing: %q, want an empty list", r.body)
	}
}

func TestStateAsksToReconnectWithoutAllScopes(t *testing.T) {
	token := &oauth2.Token{AccessToken: "<access-token>", RefreshToken: "<refresh-token>"}
	for _, tc := range []struct {
		name    string
		account AccountSettings
		want    bool
	}{
		{"saved before scopes were kept", AccountSettings{ClientID: "<client-id>", Token: token}, true},
		{"an older grant", AccountSettings{ClientID: "<client-id>", Token: token, Scopes: "user-read-playback-state user-modify-playback-state user-read-currently-playing"}, true},
		{"every scope", AccountSettings{ClientID: "<client-id>", Token: token, Scopes: strings.Join(scopes, " ")}, false},
		{"not connected", AccountSettings{ClientID: "<client-id>"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newService(t, Settings{Soloist: SoloistSettings{Mode: soloist.ModeOff}, Account: tc.account})
			var st stateView
			decode(t, call(t, s, http.MethodGet, "/desktop/spotify/state", ""), &st)
			if st.Account.Reconnect != tc.want {
				t.Errorf("reconnect = %v, want %v", st.Account.Reconnect, tc.want)
			}
		})
	}
}

func TestStateShape(t *testing.T) {
	s, _ := newService(t, Settings{})
	r := call(t, s, http.MethodGet, "/desktop/spotify/state", "")
	var got map[string]any
	decode(t, r, &got)
	for _, k := range []string{"soloist", "account", "player", "devices"} {
		if _, ok := got[k]; !ok {
			t.Errorf("state has no %q: %s", k, r.body)
		}
	}
	so, _ := got["soloist"].(map[string]any)
	for _, k := range []string{"mode", "state", "deviceName", "remote", "snapshot"} {
		if _, ok := so[k]; !ok {
			t.Errorf("soloist has no %q: %s", k, r.body)
		}
	}
	if so["mode"] != "off" || so["state"] != "off" || so["deviceName"] != testDeviceName || so["snapshot"] != nil {
		t.Errorf("soloist %v, want off, off, %q and no snapshot", so, testDeviceName)
	}
}

func TestStateRenewsTheLeaseOfItsMode(t *testing.T) {
	for _, tc := range []struct {
		query            string
		page, background bool
	}{
		{"", true, false},
		{"?mode=page", true, false},
		{"?mode=other", true, false},
		{"?mode=background", false, true},
	} {
		s, _ := newService(t, Settings{})
		if r := call(t, s, http.MethodGet, "/desktop/spotify/state"+tc.query, ""); r.status != http.StatusOK {
			t.Fatalf("state%s: status %d", tc.query, r.status)
		}
		s.poll.mu.Lock()
		page, background := !s.poll.lease.IsZero(), !s.poll.bgLease.IsZero()
		s.poll.mu.Unlock()
		if page != tc.page || background != tc.background {
			t.Errorf("state%s: page lease %v, background lease %v; want %v and %v",
				tc.query, page, background, tc.page, tc.background)
		}
	}
}

func TestSettingsShape(t *testing.T) {
	s, _ := newService(t, Settings{})
	r := call(t, s, http.MethodGet, "/desktop/spotify/settings", "")
	var got map[string]map[string]any
	decode(t, r, &got)
	keys := slices.Sorted(maps.Keys(got["soloist"]))
	want := []string{"addr", "deviceName", "hasApiKey", "launchSupported", "mode", "path"}
	if !reflect.DeepEqual(keys, want) {
		t.Errorf("soloist keys %v, want %v", keys, want)
	}
	for _, arch := range []string{"arm64", "amd64"} {
		s.goarch = arch
		var v settingsView
		decode(t, call(t, s, http.MethodGet, "/desktop/spotify/settings", ""), &v)
		if v.Soloist.LaunchSupported != (arch == "arm64") {
			t.Errorf("%s: launchSupported %v", arch, v.Soloist.LaunchSupported)
		}
	}
}

func TestCommandsAreChecked(t *testing.T) {
	s, _ := newService(t, Settings{})
	for _, body := range []string{
		`{}`,
		`{"command":"shutdown"}`,
		`{"command":"PAUSE"}`,
		`{"command":"seek"}`,
		`{"command":"seek","positionMs":-1}`,
		`{"command":"set_volume"}`,
		`{"command":"set_volume","volume":101}`,
		`{"command":"set_volume","volume":-1}`,
		`{"command":"set_shuffle"}`,
		`{"command":"set_repeat_context"}`,
		`{"command":"set_repeat_track"}`,
		`{"command":"add_to_queue"}`,
		`not json`,
	} {
		if r := call(t, s, http.MethodPost, "/desktop/spotify/soloist", body); r.status != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", body, r.status)
		}
	}
	// A valid command with no Soloist connected.
	if r := call(t, s, http.MethodPost, "/desktop/spotify/soloist", `{"command":"pause"}`); r.status != http.StatusConflict {
		t.Errorf("pause while off: status %d, want 409", r.status)
	}
}

func TestCommandReachesSoloist(t *testing.T) {
	frames := make(chan string, 16)
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Errorf("accept: %v", err)
			return
		}
		ctx := context.Background()
		_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"auth_state","logged_in":true,"is_active":false,"device_name":"Soloist"}`))
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			frames <- string(data)
		}
	}))
	t.Cleanup(fake.Close)
	addr := strings.TrimPrefix(fake.URL, "http://")
	s, _ := newService(t, Settings{Soloist: SoloistSettings{Mode: soloist.ModeConnect, Addr: addr}})

	deadline := time.Now().Add(5 * time.Second)
	var st stateView
	for {
		decode(t, call(t, s, http.MethodGet, "/desktop/spotify/state", ""), &st)
		if st.Soloist.State == soloist.StateReady {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("never ready: %+v", st.Soloist)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if st.Soloist.Remote || st.Soloist.Mode != soloist.ModeConnect || st.Soloist.Snapshot == nil {
		t.Errorf("status %+v, want connect to loopback with a snapshot", st.Soloist)
	}

	for _, tc := range []struct{ body, frame string }{
		{`{"command":"set_volume","volume":40,"enabled":true,"uri":"spotify:track:x"}`, `{"type":"command","command":"set_volume","volume":40}`},
		{`{"command":"set_repeat_context","enabled":false}`, `{"type":"command","command":"set_repeat_context","enabled":false}`},
		{`{"command":"seek","positionMs":0}`, `{"type":"command","command":"seek","position_ms":0}`},
	} {
		if r := call(t, s, http.MethodPost, "/desktop/spotify/soloist", tc.body); r.status != http.StatusNoContent {
			t.Fatalf("%s: status %d: %s", tc.body, r.status, r.body)
		}
		if got := nextCommand(t, frames); got != tc.frame {
			t.Errorf("%s: Soloist got %s, want %s", tc.body, got, tc.frame)
		}
	}
}

// nextCommand returns the next frame, skipping the requests the client sends on connect.
func nextCommand(t *testing.T, frames <-chan string) string {
	t.Helper()
	for {
		select {
		case f := <-frames:
			if strings.Contains(f, soloist.CmdGetAuthState) || strings.Contains(f, soloist.CmdGetState) ||
				strings.Contains(f, soloist.CmdGetQueue) {
				continue
			}
			return f
		case <-time.After(5 * time.Second):
			t.Fatal("no command reached Soloist")
			return ""
		}
	}
}

func TestSettingsChangeReplacesTheRunner(t *testing.T) {
	s, _ := newService(t, Settings{})
	r := call(t, s, http.MethodPut, "/desktop/spotify/settings", `{"soloist":{"mode":"connect","addr":"127.0.0.1:1"}}`)
	if r.status != http.StatusOK {
		t.Fatalf("status %d: %s", r.status, r.body)
	}
	var st stateView
	decode(t, call(t, s, http.MethodGet, "/desktop/spotify/state", ""), &st)
	if st.Soloist.Mode != soloist.ModeConnect {
		t.Errorf("mode %q after the change, want connect", st.Soloist.Mode)
	}
}

func TestContextRefusesBadURI(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusOK, `{}`))
	s, _, _ := newConnectedService(t, validToken(), api)
	for _, uri := range []string{
		"", "spotify:track:0000000000000000000001", "spotify:album:", "spotify:album:../me",
		"spotify:album:0000000000000000000001:x", "spotify:show:0000000000000000000001",
		"spotify:user::collection", "spotify:collection", "album:0000000000000000000001",
	} {
		if r := call(t, s, http.MethodGet, "/desktop/spotify/context?uri="+url.QueryEscape(uri), ""); r.status != http.StatusBadRequest {
			t.Errorf("%q: status %d, want 400", uri, r.status)
		}
	}
	if n := len(api.seen()); n != 0 {
		t.Errorf("%d Web API requests for bad URIs, want none", n)
	}
}

func TestContextRestrictedOrReconnect(t *testing.T) {
	refuse := func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/playlists/0000000000000000000002":
			answer(http.StatusOK, `{"name": "Mix", "owner": {"id": "user-1"}}`)(w, r)
		case "/v1/artists/0000000000000000000005":
			answer(http.StatusOK, `{"name": "Band"}`)(w, r)
		case "/v1/me":
			answer(http.StatusOK, `{"id": "user-1", "display_name": "Listener"}`)(w, r)
		default:
			answer(http.StatusForbidden, `{"error":{"status":403,"message":"Forbidden"}}`)(w, r)
		}
	}
	for _, tc := range []struct {
		granted, uri, want string
	}{
		{strings.Join(scopes, " "), "spotify:playlist:0000000000000000000002", UnavailableRestricted},
		{"user-read-playback-state", "spotify:playlist:0000000000000000000002", UnavailableReconnect},
		{"user-read-playback-state", "spotify:user:user-1:collection", UnavailableReconnect},
		{strings.Join(scopes, " "), "spotify:user:user-1:collection", UnavailableRestricted},
		{"user-read-playback-state", "spotify:artist:0000000000000000000005", UnavailableRestricted},
		// Spotify refuses even the header of a private playlist without the scopes.
		{"user-read-playback-state", "spotify:playlist:0000000000000000000006", UnavailableReconnect},
		{strings.Join(scopes, " "), "spotify:playlist:0000000000000000000006", UnavailableRestricted},
	} {
		api := newFakeSpotify(t, refuse)
		f := newFakeAccounts(t)
		s, _, _ := newAccountService(t, f, AccountSettings{ClientID: testClientID, Token: validToken(), Scopes: tc.granted})
		s.mu.Lock()
		s.apiBase = api.srv.URL + "/v1"
		s.mu.Unlock()
		r := call(t, s, http.MethodGet, "/desktop/spotify/context?uri="+url.QueryEscape(tc.uri), "")
		if r.status != http.StatusOK {
			t.Errorf("%s with %q: status %d: %s", tc.uri, tc.granted, r.status, r.body)
			continue
		}
		var got map[string]any
		decode(t, r, &got)
		if got["uri"] != tc.uri || got["tracks"] != nil || got["unavailable"] != tc.want {
			t.Errorf("%s with %q: %v, want null tracks %s", tc.uri, tc.granted, got, tc.want)
		}
		// Before the poller fetched the account's name, Liked Songs fetch it.
		if strings.HasSuffix(tc.uri, ":collection") && got["owner"] != "Listener" {
			t.Errorf("%s: owner %v, want the account's name", tc.uri, got["owner"])
		}
	}
}

func TestLikedSongsTakeThePolledName(t *testing.T) {
	api := newFakeSpotify(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/me/player":
			answer(http.StatusNoContent, "")(w, r)
		case "/v1/me/player/devices":
			answer(http.StatusOK, `{"devices":[]}`)(w, r)
		case "/v1/me":
			answer(http.StatusOK, `{"id":"user-1","display_name":"Listener"}`)(w, r)
		default:
			answer(http.StatusOK, `{"items":[],"next":null,"total":0}`)(w, r)
		}
	})
	s, _, _ := newConnectedService(t, validToken(), api)
	deadline := time.Now().Add(10 * time.Second)
	for {
		var st stateView
		decode(t, call(t, s, http.MethodGet, "/desktop/spotify/state", ""), &st)
		if st.Account.User != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the account's name was never polled: %+v", st.Account)
		}
		time.Sleep(10 * time.Millisecond)
	}
	before := len(api.seen())
	r := call(t, s, http.MethodGet, "/desktop/spotify/context?uri=spotify:user:user-1:collection", "")
	var got PlayingContext
	decode(t, r, &got)
	if got.Owner != "Listener" || got.Tracks == nil || len(got.Tracks) != 0 {
		t.Errorf("Liked Songs %+v, want the polled name and no tracks", got)
	}
	for _, req := range api.seen()[before:] {
		if req.path == "/v1/me" {
			t.Errorf("fetched /v1/me again, though the poller had the name")
		}
	}
}

func TestContextRateLimitHoldsOff(t *testing.T) {
	api := newFakeSpotify(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "3")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	s, _, _ := newConnectedService(t, validToken(), api)
	const path = "/desktop/spotify/context?uri=spotify:album:0000000000000000000001"
	r := call(t, s, http.MethodGet, path, "")
	if r.status != http.StatusTooManyRequests || r.header.Get("Retry-After") != "3" {
		t.Errorf("GET context: status %d, Retry-After %q; want 429 and 3", r.status, r.header.Get("Retry-After"))
	}
	before := len(api.seen())
	if r = call(t, s, http.MethodGet, path, ""); r.status != http.StatusTooManyRequests {
		t.Errorf("GET context while waiting: status %d, want 429", r.status)
	}
	if n := len(api.seen()) - before; n != 0 {
		t.Errorf("%d requests while waiting, want none", n)
	}
	if r = call(t, s, http.MethodGet, "/desktop/spotify/queue", ""); r.status != http.StatusTooManyRequests {
		t.Errorf("GET queue while waiting: status %d, want 429", r.status)
	}
}

// A failed fetch names the list the page asked for, which shows the message as it is.
func TestContextFailureNamesTheList(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusInternalServerError, `{"error":{"status":500,"message":"Server error"}}`))
	s, _, _ := newConnectedService(t, validToken(), api)
	for _, tc := range []struct{ uri, want string }{
		{"spotify:album:0000000000000000000001", "Spotify didn't send the album"},
		{"spotify:playlist:0000000000000000000002", "Spotify didn't send the playlist"},
		{"spotify:artist:0000000000000000000005", "Spotify didn't send the artist"},
		{"spotify:user:user-1:collection", "Spotify didn't send Liked Songs"},
	} {
		r := call(t, s, http.MethodGet, "/desktop/spotify/context?uri="+url.QueryEscape(tc.uri), "")
		if r.status != http.StatusBadGateway || strings.TrimSpace(r.body) != tc.want {
			t.Errorf("%s: status %d, body %q; want 502 and %q", tc.uri, r.status, r.body, tc.want)
		}
	}
}

func TestContextWithoutAccount(t *testing.T) {
	s, _ := newService(t, Settings{})
	if r := call(t, s, http.MethodGet, "/desktop/spotify/context?uri=spotify:album:0000000000000000000001", ""); r.status != http.StatusConflict {
		t.Errorf("status %d, want 409", r.status)
	}
}

func TestSearchRoute(t *testing.T) {
	const path = "/desktop/spotify/search"
	s, _ := newService(t, Settings{})
	if r := call(t, s, http.MethodGet, path+"?q=abba", ""); r.status != http.StatusConflict {
		t.Errorf("search without an account: status %d, want 409", r.status)
	}

	api := newFakeSpotify(t, answer(http.StatusOK, `{"tracks": {"total": 1, "items": [
		{"uri": "spotify:track:0000000000000000000001", "name": "Song", "artists": [{"name": "A"}]}]}}`))
	s, _, _ = newConnectedService(t, validToken(), api)
	before := len(api.seen())
	for _, tc := range []struct{ name, query string }{
		{"empty q", "?q="},
		{"blank q", "?q=%20%20"},
		{"no q", ""},
		{"long q", "?q=" + strings.Repeat("a", 201)},
		{"bad type", "?q=a&type=show"},
		{"repeated type", "?q=a&type=track,track"},
		{"empty type in a list", "?q=a&type=track,"},
		{"text offset", "?q=a&offset=x"},
		{"negative offset", "?q=a&offset=-1"},
		{"offset past the cap", "?q=a&offset=1001"},
	} {
		if r := call(t, s, http.MethodGet, path+tc.query, ""); r.status != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", tc.name, r.status)
		}
	}
	if n := len(api.seen()) - before; n != 0 {
		t.Errorf("%d requests for bad input, want none", n)
	}

	r := call(t, s, http.MethodGet, path+"?q=abba&type=track&offset=1000", "")
	if r.status != http.StatusOK || r.header.Get("Cache-Control") != "no-store" {
		t.Fatalf("search: status %d, Cache-Control %q; want 200 and no-store", r.status, r.header.Get("Cache-Control"))
	}
	var got struct {
		Tracks  *Page[Track]
		Albums  *Page[AlbumSummary]
		Artists *Page[ArtistSummary]
	}
	decode(t, r, &got)
	if got.Tracks == nil || len(got.Tracks.Items) != 1 || got.Tracks.Items[0].Name != "Song" || got.Albums != nil || got.Artists != nil {
		t.Fatalf("search %+v, want one track and no other type", got)
	}
	if !strings.Contains(r.body, `"next":1001`) {
		t.Errorf("search body %s, want the next offset 1001", r.body)
	}
	req := api.seen()[len(api.seen())-1]
	if q, _ := url.ParseQuery(req.query); q.Get("type") != "track" || q.Get("offset") != "1000" || q.Get("q") != "abba" {
		t.Errorf("Spotify got %s", req.query)
	}
	call(t, s, http.MethodGet, path+"?q=abba", "")
	if q, _ := url.ParseQuery(api.seen()[len(api.seen())-1].query); q.Get("type") != "track,album,artist" {
		t.Errorf("default type %q, want all three", q.Get("type"))
	}
}

func TestSearchRateLimitHoldsOff(t *testing.T) {
	api := newFakeSpotify(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "3")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	s, _, _ := newConnectedService(t, validToken(), api)
	const path = "/desktop/spotify/search?q=abba"
	r := call(t, s, http.MethodGet, path, "")
	if r.status != http.StatusTooManyRequests || r.header.Get("Retry-After") != "3" {
		t.Errorf("GET search: status %d, Retry-After %q; want 429 and 3", r.status, r.header.Get("Retry-After"))
	}
	before := len(api.seen())
	if r = call(t, s, http.MethodGet, path, ""); r.status != http.StatusTooManyRequests {
		t.Errorf("GET search while waiting: status %d, want 429", r.status)
	}
	if n := len(api.seen()) - before; n != 0 {
		t.Errorf("%d requests while waiting, want none", n)
	}
}

func TestArtistAlbumsRoute(t *testing.T) {
	const path = "/desktop/spotify/artist-albums"
	const id = "0000000000000000000005"
	s, _ := newService(t, Settings{})
	if r := call(t, s, http.MethodGet, path+"?id="+id, ""); r.status != http.StatusConflict {
		t.Errorf("without an account: status %d, want 409", r.status)
	}

	api := newFakeSpotify(t, answer(http.StatusOK, `{"total": 1, "items": [
		{"uri": "spotify:album:0000000000000000000001", "name": "Album", "album_type": "album", "release_date": "2020"}]}`))
	s, _, _ = newConnectedService(t, validToken(), api)
	before := len(api.seen())
	for _, tc := range []struct{ name, query string }{
		{"no id", ""},
		{"empty id", "?id="},
		{"id with a slash", "?id=a/b"},
		{"id with a dot", "?id=a.b"},
		{"text offset", "?id=" + id + "&offset=x"},
		{"negative offset", "?id=" + id + "&offset=-1"},
		{"offset past the cap", "?id=" + id + "&offset=1001"},
	} {
		if r := call(t, s, http.MethodGet, path+tc.query, ""); r.status != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", tc.name, r.status)
		}
	}
	if n := len(api.seen()) - before; n != 0 {
		t.Errorf("%d requests for bad input, want none", n)
	}

	r := call(t, s, http.MethodGet, path+"?id="+id+"&offset=20", "")
	if r.status != http.StatusOK || r.header.Get("Cache-Control") != "no-store" {
		t.Fatalf("artist albums: status %d, Cache-Control %q; want 200 and no-store", r.status, r.header.Get("Cache-Control"))
	}
	var got Page[AlbumSummary]
	decode(t, r, &got)
	if len(got.Items) != 1 || got.Items[0].Name != "Album" || got.Items[0].Year != "2020" {
		t.Errorf("page %+v, want the one album", got)
	}
	req := api.seen()[len(api.seen())-1]
	if q, _ := url.ParseQuery(req.query); req.path != "/v1/artists/"+id+"/albums" || q.Get("offset") != "20" {
		t.Errorf("Spotify got %s?%s", req.path, req.query)
	}
}

func TestArtistAlbumsRateLimitHoldsOff(t *testing.T) {
	api := newFakeSpotify(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "3")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	s, _, _ := newConnectedService(t, validToken(), api)
	const path = "/desktop/spotify/artist-albums?id=0000000000000000000005"
	r := call(t, s, http.MethodGet, path, "")
	if r.status != http.StatusTooManyRequests || r.header.Get("Retry-After") != "3" {
		t.Errorf("GET: status %d, Retry-After %q; want 429 and 3", r.status, r.header.Get("Retry-After"))
	}
	before := len(api.seen())
	if r = call(t, s, http.MethodGet, path, ""); r.status != http.StatusTooManyRequests {
		t.Errorf("GET while waiting: status %d, want 429", r.status)
	}
	if n := len(api.seen()) - before; n != 0 {
		t.Errorf("%d requests while waiting, want none", n)
	}
}
