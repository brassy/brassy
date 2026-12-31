package spotify

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/oauth2"

	"github.com/brassy/brassy/desktop/internal/soloist"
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
	for _, route := range [][2]string{
		{http.MethodPut, "/desktop/spotify/settings"},
		{http.MethodPost, "/desktop/spotify/soloist"},
		{http.MethodPost, "/desktop/spotify/queue"},
		{http.MethodPost, "/desktop/spotify/private/signin"},
		{http.MethodDelete, "/desktop/spotify/private/account"},
		{http.MethodPut, "/desktop/spotify/library"},
		{http.MethodDelete, "/desktop/spotify/library"},
		{http.MethodPost, "/desktop/spotify/playlists"},
		{http.MethodPost, "/desktop/spotify/playlists/0000000000000000000001/items"},
		{http.MethodPut, "/desktop/spotify/playlists/0000000000000000000001"},
		{http.MethodDelete, "/desktop/spotify/playlists/0000000000000000000001/items"},
		{http.MethodPut, "/desktop/spotify/playlists/0000000000000000000001/items"},
	} {
		method, path := route[0], route[1]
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
		{http.MethodDelete, "/desktop/spotify/playlists", http.StatusMethodNotAllowed},
		{http.MethodGet, "/desktop/spotify/library", http.StatusMethodNotAllowed},
		{http.MethodPost, "/desktop/spotify/library/contains", http.StatusMethodNotAllowed},
		{http.MethodGet, "/desktop/spotify/playlists/0000000000000000000001/items", http.StatusMethodNotAllowed},
		{http.MethodGet, "/desktop/spotify/playlists/0000000000000000000001", http.StatusMethodNotAllowed},
		{http.MethodPost, "/desktop/spotify/playlists/0000000000000000000001", http.StatusMethodNotAllowed},
		{http.MethodDelete, "/desktop/spotify/playlists/0000000000000000000001", http.StatusMethodNotAllowed},
		{http.MethodPost, "/desktop/spotify/saved-albums", http.StatusMethodNotAllowed},
		{http.MethodPost, "/desktop/spotify/saved-shows", http.StatusMethodNotAllowed},
		{http.MethodPost, "/desktop/spotify/top-artists", http.StatusMethodNotAllowed},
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
	want := queueView{
		Tracks: []Track{
			{
				URI:        "spotify:track:0000000000000000000001",
				Name:       "Next",
				Artists:    []string{"A"},
				ArtistURIs: []string{""},
			},
		},
	}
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
		{"a grant before top artists", AccountSettings{ClientID: "<client-id>", Token: token, Scopes: strings.Join(slices.DeleteFunc(slices.Clone(scopes), func(s string) bool { return s == "user-top-read" }), " ")}, true},
		{"a grant before library writes", AccountSettings{ClientID: "<client-id>", Token: token, Scopes: strings.Join(slices.DeleteFunc(slices.Clone(scopes), func(s string) bool {
			return strings.HasPrefix(s, "playlist-modify-") || s == "user-library-modify" || strings.HasPrefix(s, "user-follow-")
		}), " ")}, true},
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
	var got struct {
		Soloist map[string]any `json:"soloist"`
	}
	decode(t, r, &got)
	keys := slices.Sorted(maps.Keys(got.Soloist))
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
	if r := call(
		t,
		s,
		http.MethodPost,
		"/desktop/spotify/soloist",
		`{"command":"pause"}`,
	); r.status != http.StatusConflict {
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
		_ = conn.Write(
			ctx,
			websocket.MessageText,
			[]byte(`{"type":"auth_state","logged_in":true,"is_active":false,"device_name":"Soloist"}`),
		)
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
		"spotify:album:0000000000000000000001:x", "spotify:show:", "spotify:show:../me", "spotify:show:0000000000000000000001:x",
		"spotify:user::collection", "spotify:collection", "album:0000000000000000000001",
	} {
		if r := call(
			t,
			s,
			http.MethodGet,
			"/desktop/spotify/context?uri="+url.QueryEscape(uri),
			"",
		); r.status != http.StatusBadRequest {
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
		// A sign-in lacking only the newer scopes still holds what a list needs.
		{"playlist-read-private playlist-read-collaborative user-library-read", "spotify:playlist:0000000000000000000002", UnavailableRestricted},
		{"playlist-read-private playlist-read-collaborative user-library-read", "spotify:user:user-1:collection", UnavailableRestricted},
		{"playlist-read-private", "spotify:playlist:0000000000000000000002", UnavailableReconnect},
		// Spotify refuses even the header of a private playlist without the scopes.
		{"user-read-playback-state", "spotify:playlist:0000000000000000000006", UnavailableReconnect},
		{strings.Join(scopes, " "), "spotify:playlist:0000000000000000000006", UnavailableRestricted},
	} {
		api := newFakeSpotify(t, refuse)
		f := newFakeAccounts(t)
		s, _, _ := newAccountService(
			t,
			f,
			AccountSettings{ClientID: testClientID, Token: validToken(), Scopes: tc.granted},
		)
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
	api := newFakeSpotify(
		t,
		answer(http.StatusInternalServerError, `{"error":{"status":500,"message":"Server error"}}`),
	)
	s, _, _ := newConnectedService(t, validToken(), api)
	for _, tc := range []struct{ uri, want string }{
		{"spotify:album:0000000000000000000001", "Spotify didn't send the album"},
		{"spotify:playlist:0000000000000000000002", "Spotify didn't send the playlist"},
		{"spotify:artist:0000000000000000000005", "Spotify didn't send the artist"},
		{"spotify:show:0000000000000000000006", "Spotify didn't send the show"},
		{"spotify:user:user-1:collection", "Spotify didn't send Liked Songs"},
	} {
		r := call(t, s, http.MethodGet, "/desktop/spotify/context?uri="+url.QueryEscape(tc.uri), "")
		if r.status != http.StatusBadGateway || strings.TrimSpace(r.body) != tc.want {
			t.Errorf("%s: status %d, body %q; want 502 and %q", tc.uri, r.status, r.body, tc.want)
		}
	}
}

// Liked Songs' tracks can arrive and the account's name, a later call, still fail.
func TestContextFailureNamesTheAccountName(t *testing.T) {
	api := newFakeSpotify(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/me/tracks" {
			answer(http.StatusOK, `{"items":[],"total":0}`)(w, r)
			return
		}
		answer(http.StatusInternalServerError, `{"error":{"status":500,"message":"Server error"}}`)(w, r)
	})
	s, _, _ := newConnectedService(t, validToken(), api)
	r := call(t, s, http.MethodGet, "/desktop/spotify/context?uri=spotify:user:user-1:collection", "")
	const want = "Spotify didn't send the account's name"
	if r.status != http.StatusBadGateway || strings.TrimSpace(r.body) != want {
		t.Errorf("status %d, body %q; want 502 and %q", r.status, r.body, want)
	}
}

func TestContextWithoutAccount(t *testing.T) {
	s, _ := newService(t, Settings{})
	if r := call(
		t,
		s,
		http.MethodGet,
		"/desktop/spotify/context?uri=spotify:album:0000000000000000000001",
		"",
	); r.status != http.StatusConflict {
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
	if got.Tracks == nil || len(got.Tracks.Items) != 1 || got.Tracks.Items[0].Name != "Song" || got.Albums != nil ||
		got.Artists != nil {
		t.Fatalf("search %+v, want one track and no other type", got)
	}
	if !strings.Contains(r.body, `"next":1001`) {
		t.Errorf("search body %s, want the next offset 1001", r.body)
	}
	req := api.seen()[len(api.seen())-1]
	if q, _ := url.ParseQuery(
		req.query,
	); q.Get("type") != "track" || q.Get("offset") != "1000" ||
		q.Get("q") != "abba" {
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
		{"another group", "?id=" + id + "&group=album,single"},
	} {
		if r := call(t, s, http.MethodGet, path+tc.query, ""); r.status != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", tc.name, r.status)
		}
	}
	if n := len(api.seen()) - before; n != 0 {
		t.Errorf("%d requests for bad input, want none", n)
	}

	r := call(t, s, http.MethodGet, path+"?id="+id+"&group=appears_on&offset=20", "")
	if r.status != http.StatusOK || r.header.Get("Cache-Control") != "no-store" {
		t.Fatalf(
			"artist albums: status %d, Cache-Control %q; want 200 and no-store",
			r.status,
			r.header.Get("Cache-Control"),
		)
	}
	var got Page[AlbumSummary]
	decode(t, r, &got)
	if len(got.Items) != 1 || got.Items[0].Name != "Album" || got.Items[0].Year != "2020" {
		t.Errorf("page %+v, want the one album", got)
	}
	req := api.seen()[len(api.seen())-1]
	if q, _ := url.ParseQuery(req.query); req.path != "/v1/artists/"+id+"/albums" || q.Get("offset") != "20" ||
		q.Get("include_groups") != "appears_on" {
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

// newRecentService starts a service signed in with every scope, calling the Web API at api.
func newRecentService(t *testing.T, api *fakeSpotify) *Service {
	t.Helper()
	f := newFakeAccounts(t)
	s, _, _ := newAccountService(
		t,
		f,
		AccountSettings{ClientID: testClientID, Token: validToken(), Scopes: strings.Join(scopes, " ")},
	)
	s.mu.Lock()
	s.apiBase = api.srv.URL + "/v1"
	s.mu.Unlock()
	return s
}

// playedJSON is a recently played item of the track n, from contextURI or from no context.
func playedJSON(n int, contextURI string) string {
	c := "null"
	if contextURI != "" {
		c = fmt.Sprintf(`{"type": "album", "uri": %q}`, contextURI)
	}
	return fmt.Sprintf(
		`{"track": {"uri": "spotify:track:%022d", "name": "Track %d"}, "played_at": "2026-12-05T10:00:%02d.000Z", "context": %s}`,
		n,
		n,
		59-n,
		c,
	)
}

func recentJSON(items ...string) string {
	return `{"items": [` + strings.Join(items, ",") + `], "next": null}`
}

func getRecent(t *testing.T, s *Service) recentView {
	t.Helper()
	r := call(t, s, http.MethodGet, "/desktop/spotify/recent", "")
	if r.status != http.StatusOK || r.header.Get("Cache-Control") != "no-store" {
		t.Fatalf("recent: status %d, Cache-Control %q: %s", r.status, r.header.Get("Cache-Control"), r.body)
	}
	var v recentView
	decode(t, r, &v)
	return v
}

func albumURI(n int) string { return fmt.Sprintf("spotify:album:%022d", n) }

func TestRecentKeepsTheNewestOfEachContext(t *testing.T) {
	var items []string
	// Albums 1 to 12, newest first, each played twice; the older play comes later.
	for i := 1; i <= 12; i++ {
		items = append(items, playedJSON(i, albumURI(i)))
	}
	for i := 1; i <= 12; i++ {
		items = append(items, playedJSON(20+i, albumURI(i)))
	}
	api := newFakeSpotify(t, answer(http.StatusOK, recentJSON(items...)))
	s := newRecentService(t, api)
	v := getRecent(t, s)
	if v.Unavailable != "" || len(v.Entries) != maxRecent {
		t.Fatalf("%d entries, unavailable %q; want %d", len(v.Entries), v.Unavailable, maxRecent)
	}
	for i, e := range v.Entries {
		n := i + 1
		if e.Context == nil || e.Context.URI != albumURI(n) || e.Track.URI != fmt.Sprintf("spotify:track:%022d", n) {
			t.Errorf("entry %d: %+v, want album %d's newest play", i, e, n)
		}
	}
	if v.Entries[0].PlayedAt != "2026-12-05T10:00:58.000Z" {
		t.Errorf("playedAt %q", v.Entries[0].PlayedAt)
	}
	if n := len(api.seen()); n != 1 {
		t.Errorf("%d requests for albums, want 1", n)
	}
}

// playedJSONAt is playedJSON for the track n at the unix-ms time ms.
func playedJSONAt(n int, contextURI string, ms int64) string {
	return strings.Replace(playedJSON(n, contextURI), fmt.Sprintf("2026-12-05T10:00:%02d.000Z", 59-n),
		time.UnixMilli(ms).UTC().Format("2006-01-02T15:04:05.000Z"), 1)
}

func TestRecentPagesBack(t *testing.T) {
	// 50 plays of albums 1 to 50, played at 1,000,000 ms minus 1,000 ms each.
	var items []string
	for i := 1; i <= 50; i++ {
		items = append(items, playedJSONAt(i, albumURI(i), 1_000_000-int64(i)*1000))
	}
	api := newFakeSpotify(t, answer(http.StatusOK, recentJSON(items...)))
	s := newRecentService(t, api)
	r := call(t, s, http.MethodGet, "/desktop/spotify/recent?before=2000000", "")
	if r.status != http.StatusOK {
		t.Fatalf("status %d: %s", r.status, r.body)
	}
	var v recentView
	decode(t, r, &v)
	// The first 9 albums fill the entries, so the next page starts after the 9th play.
	if len(v.Entries) != maxRecent || v.Before != "991000" {
		t.Errorf("%d entries, before %q; want %d, 991000", len(v.Entries), v.Before, maxRecent)
	}
	if reqs := api.seen(); len(reqs) != 1 || reqs[0].query != "before=2000000&limit=50" {
		t.Errorf("requests %+v, want one with before=2000000", reqs)
	}
}

func TestRecentBeforeOnlyWhenSpotifyMayHaveMore(t *testing.T) {
	// 20 plays of 3 albums: read to the end, and not a full 50, so there is nothing older.
	var items []string
	for i := 1; i <= 20; i++ {
		items = append(items, playedJSON(i, albumURI(i%3+1)))
	}
	s := newRecentService(t, newFakeSpotify(t, answer(http.StatusOK, recentJSON(items...))))
	if v := getRecent(t, s); len(v.Entries) != 3 || v.Before != "" {
		t.Errorf("%d entries, before %q; want 3, none", len(v.Entries), v.Before)
	}
	// 50 plays of 3 albums: Spotify's whole page, so the cursor is the last play's time.
	items = nil
	for i := 1; i <= 50; i++ {
		items = append(items, playedJSONAt(i, albumURI(i%3+1), 1_000_000-int64(i)*1000))
	}
	s = newRecentService(t, newFakeSpotify(t, answer(http.StatusOK, recentJSON(items...))))
	if v := getRecent(t, s); len(v.Entries) != 3 || v.Before != "950000" {
		t.Errorf("%d entries, before %q; want 3, 950000", len(v.Entries), v.Before)
	}
}

func TestRecentBeforeWhenTheEntriesFillBeforeAFullPage(t *testing.T) {
	// 20 plays of 12 albums: not a full 50, but the entries fill at the 9th play, and the 10th
	// to 20th are older than what was read.
	var items []string
	for i := 1; i <= 20; i++ {
		items = append(items, playedJSONAt(i, albumURI(i%12+1), 1_000_000-int64(i)*1000))
	}
	s := newRecentService(t, newFakeSpotify(t, answer(http.StatusOK, recentJSON(items...))))
	if v := getRecent(t, s); len(v.Entries) != maxRecent || v.Before != "991000" {
		t.Errorf("%d entries, before %q; want %d, 991000", len(v.Entries), v.Before, maxRecent)
	}
}

func TestRecentOlderPageHasNoLastTrackWithoutContext(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusOK, recentJSON(playedJSON(1, ""), playedJSON(2, albumURI(1)))))
	s := newRecentService(t, api)
	r := call(t, s, http.MethodGet, "/desktop/spotify/recent?before=2000000", "")
	var v recentView
	decode(t, r, &v)
	if len(v.Entries) != 1 || v.Entries[0].Context == nil || v.Entries[0].Context.URI != albumURI(1) {
		t.Errorf("entries %+v, want only album 1", v.Entries)
	}
}

func TestRecentRejectsABadBefore(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusOK, recentJSON()))
	s := newRecentService(t, api)
	for _, before := range []string{"abc", "-5", "0", "1.5"} {
		if r := call(
			t,
			s,
			http.MethodGet,
			"/desktop/spotify/recent?before="+before,
			"",
		); r.status != http.StatusBadRequest {
			t.Errorf("before=%s: status %d, want 400", before, r.status)
		}
	}
	if n := len(api.seen()); n != 0 {
		t.Errorf("%d Spotify requests for a bad before, want none", n)
	}
}

func TestRecentKeepsALastTrackWithoutContext(t *testing.T) {
	for _, newest := range []string{"", "spotify:show:0000000000000000000009"} {
		api := newFakeSpotify(t, answer(http.StatusOK, recentJSON(
			playedJSON(1, newest),
			playedJSON(2, albumURI(1)),
			playedJSON(3, ""),
			playedJSON(4, "spotify:show:0000000000000000000009"),
			playedJSON(5, "spotify:user:user-1:playlist:0000000000000000000002"),
			playedJSON(6, albumURI(2)),
			playedJSON(7, "spotify:playlist:0000000000000000000002"),
		)))
		s := newRecentService(t, api)
		v := getRecent(t, s)
		var got []string
		for _, e := range v.Entries {
			uri := "none"
			if e.Context != nil {
				uri = e.Context.URI
			}
			got = append(got, e.Track.URI+" "+uri)
		}
		want := []string{
			"spotify:track:0000000000000000000001 none",
			"spotify:track:0000000000000000000002 " + albumURI(1),
			"spotify:track:0000000000000000000005 spotify:playlist:0000000000000000000002",
			"spotify:track:0000000000000000000006 " + albumURI(2),
		}
		if !slices.Equal(got, want) {
			t.Errorf("newest from %q: entries %q, want %q", newest, got, want)
		}
	}
}

func TestRecentNamesAlbumsArtistsAndLikedSongsWithoutCalls(t *testing.T) {
	track := func(n int, contextURI string) string {
		return fmt.Sprintf(`{"track": {"uri": "spotify:track:%022d", "name": "Song",
			"artists": [{"uri": "spotify:artist:0000000000000000000005", "name": "A"},
				{"uri": "spotify:artist:0000000000000000000006", "name": "B"}],
			"album": {"uri": "spotify:album:0000000000000000000001", "name": "Album",
				"external_urls": {"spotify": "https://open.spotify.com/album/0000000000000000000001"},
				"images": [{"url": "https://i.scdn.co/image/big"}],
				"artists": [{"uri": "spotify:artist:0000000000000000000005", "name": "A"}]}},
			"played_at": "2026-12-05T10:00:00.000Z", "context": {"type": "x", "uri": %q}}`, n, contextURI)
	}
	api := newFakeSpotify(t, answer(http.StatusOK, recentJSON(
		track(1, "spotify:album:0000000000000000000001"),
		track(2, "spotify:artist:0000000000000000000006"),
		track(3, "spotify:artist:0000000000000000000007"),
		track(4, "spotify:user:user-1:collection"),
		// A relinked track's album differs from the album it played from: no link from it.
		track(5, "spotify:album:0000000000000000000008"),
	)))
	s := newRecentService(t, api)
	entries := getRecent(t, s).Entries
	got := make([]recentContext, 0, len(entries))
	for _, e := range entries {
		got = append(got, *e.Context)
	}
	want := []recentContext{
		{
			URI:      "spotify:album:0000000000000000000001",
			Type:     "album",
			Name:     "Album",
			CoverURL: "https://i.scdn.co/image/big",
			URL:      "https://open.spotify.com/album/0000000000000000000001",
			// The album's own artist, not the track's guest B.
			Artists:    []string{"A"},
			ArtistURIs: []string{"spotify:artist:0000000000000000000005"},
		},
		{
			URI:      "spotify:artist:0000000000000000000006",
			Type:     "artist",
			Name:     "B",
			CoverURL: "https://i.scdn.co/image/big",
			URL:      "https://open.spotify.com/artist/0000000000000000000006",
		},
		{
			URI:      "spotify:artist:0000000000000000000007",
			Type:     "artist",
			Name:     "A",
			CoverURL: "https://i.scdn.co/image/big",
			URL:      "https://open.spotify.com/artist/0000000000000000000007",
		},
		{
			URI:  "spotify:user:user-1:collection",
			Type: "collection",
			Name: "Liked Songs",
			URL:  "https://open.spotify.com/collection/tracks",
		},
		{
			URI:      "spotify:album:0000000000000000000008",
			Type:     "album",
			Name:     "Album",
			CoverURL: "https://i.scdn.co/image/big",
			URL:      "https://open.spotify.com/album/0000000000000000000008",
			// The album's own artist, not the track's guest B.
			Artists:    []string{"A"},
			ArtistURIs: []string{"spotify:artist:0000000000000000000005"},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("contexts %+v\nwant %+v", got, want)
	}
	if n := len(api.seen()); n != 1 {
		t.Errorf("%d requests, want 1", n)
	}
}

func TestRecentLooksUpEachPlaylistOnce(t *testing.T) {
	const mine, theirs, failing = "spotify:playlist:0000000000000000000002", "spotify:playlist:0000000000000000000003",
		"spotify:playlist:0000000000000000000004"
	api := newFakeSpotify(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/me/player/recently-played":
			answer(http.StatusOK, recentJSON(playedJSON(1, mine), playedJSON(2, theirs), playedJSON(3, failing)))(w, r)
		case "/v1/playlists/0000000000000000000004":
			answer(http.StatusInternalServerError, `{"error":{"status":500,"message":"Server error"}}`)(w, r)
		case "/v1/playlists/0000000000000000000002":
			answer(http.StatusOK, `{"name": "Mix", "images": [{"url": "https://i.scdn.co/image/mosaic"}],
				"external_urls": {"spotify": "https://open.spotify.com/playlist/0000000000000000000002"}}`)(w, r)
		default:
			answer(http.StatusNotFound, `{"error":{"status":404,"message":"Not found."}}`)(w, r)
		}
	})
	s := newRecentService(t, api)
	want := []recentContext{
		{
			URI: mine, Type: "playlist", Name: "Mix", CoverURL: "https://i.scdn.co/image/mosaic",
			URL: "https://open.spotify.com/playlist/0000000000000000000002",
		},
		{URI: theirs, Type: "playlist", URL: "https://open.spotify.com/playlist/0000000000000000000003"},
		{URI: failing, Type: "playlist", URL: "https://open.spotify.com/playlist/0000000000000000000004"},
	}
	for round := range 2 {
		before := len(api.seen())
		entries := getRecent(t, s).Entries
		got := make([]recentContext, 0, len(entries))
		for _, e := range entries {
			got = append(got, *e.Context)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("round %d: contexts %+v\nwant %+v", round, got, want)
		}
		var looked []string
		for _, req := range api.seen()[before:] {
			if strings.HasPrefix(req.path, "/v1/playlists/") {
				looked = append(looked, req.path)
			}
		}
		// The refused one is kept unnamed; the one that failed is asked for again.
		wantLooked := []string{"/v1/playlists/0000000000000000000004"}
		if round == 0 {
			wantLooked = []string{
				"/v1/playlists/0000000000000000000002", "/v1/playlists/0000000000000000000003",
				"/v1/playlists/0000000000000000000004",
			}
		}
		if !slices.Equal(looked, wantLooked) {
			t.Errorf("round %d: looked up %q, want %q", round, looked, wantLooked)
		}
	}
}

func TestPlaylistHeadersAreKeptPerSignIn(t *testing.T) {
	s, _ := newService(t, Settings{})
	const uri = "spotify:playlist:0000000000000000000002"
	s.keepPlaylistHeader(1, uri, PlaylistHeader{Name: "Mix"})
	if h, ok := s.playlistHeader(1, uri); !ok || h.Name != "Mix" {
		t.Errorf("kept header %+v, %v", h, ok)
	}
	if _, ok := s.playlistHeader(2, uri); ok {
		t.Error("a new sign-in got the header of the old one")
	}
	s.keepPlaylistHeader(2, uri, PlaylistHeader{Name: "Mine"})
	// A request of the old sign-in, still under way, neither replaces nor drops the new one's.
	s.keepPlaylistHeader(1, uri, PlaylistHeader{Name: "Mix"})
	if h, ok := s.playlistHeader(2, uri); !ok || h.Name != "Mine" {
		t.Errorf("after an old sign-in's header: %+v, %v; want the new sign-in's", h, ok)
	}
	for i := range maxPlaylistHeaders + 1 {
		s.keepPlaylistHeader(2, fmt.Sprintf("spotify:playlist:%022d", i), PlaylistHeader{})
	}
	s.mu.Lock()
	n := len(s.playlists)
	s.mu.Unlock()
	if n != maxPlaylistHeaders {
		t.Errorf("%d headers kept, want %d", n, maxPlaylistHeaders)
	}
}

func TestRecentAsksToReconnectWithoutTheScope(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusOK, recentJSON(playedJSON(1, albumURI(1)))))
	f := newFakeAccounts(t)
	granted := strings.Join(
		slices.DeleteFunc(slices.Clone(scopes), func(s string) bool { return s == "user-read-recently-played" }),
		" ",
	)
	s, _, _ := newAccountService(t, f, AccountSettings{ClientID: testClientID, Token: validToken(), Scopes: granted})
	s.mu.Lock()
	s.apiBase = api.srv.URL + "/v1"
	s.mu.Unlock()
	r := call(t, s, http.MethodGet, "/desktop/spotify/recent", "")
	if r.status != http.StatusOK || r.body != "{\"unavailable\":\"reconnect\",\"entries\":[]}\n" {
		t.Errorf("recent without the scope: status %d, %q", r.status, r.body)
	}
	if n := len(api.seen()); n != 0 {
		t.Errorf("%d requests without the scope, want none", n)
	}
}

func TestRecentRateLimitHoldsOff(t *testing.T) {
	api := newFakeSpotify(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "3")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	s := newRecentService(t, api)
	r := call(t, s, http.MethodGet, "/desktop/spotify/recent", "")
	if r.status != http.StatusTooManyRequests || r.header.Get("Retry-After") != "3" {
		t.Errorf("GET recent: status %d, Retry-After %q; want 429 and 3", r.status, r.header.Get("Retry-After"))
	}
	before := len(api.seen())
	if r = call(t, s, http.MethodGet, "/desktop/spotify/recent", ""); r.status != http.StatusTooManyRequests {
		t.Errorf("GET recent while waiting: status %d, want 429", r.status)
	}
	if n := len(api.seen()) - before; n != 0 {
		t.Errorf("%d requests while waiting, want none", n)
	}
}

// A 429 on a playlist's header leaves it and the playlists after it unnamed, and holds off.
func TestRecentPlaylistRateLimitLeavesThemUnnamed(t *testing.T) {
	const first, second = "spotify:playlist:0000000000000000000002", "spotify:playlist:0000000000000000000003"
	api := newFakeSpotify(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/me/player/recently-played" {
			answer(http.StatusOK, recentJSON(playedJSON(1, first), playedJSON(2, second)))(w, r)
			return
		}
		w.Header().Set("Retry-After", "3")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	s := newRecentService(t, api)
	v := getRecent(t, s)
	if len(v.Entries) != 2 || v.Entries[0].Context.Name != "" || v.Entries[1].Context.Name != "" {
		t.Errorf("entries %+v, want both unnamed", v.Entries)
	}
	if n := len(api.seen()); n != 2 {
		t.Errorf("%d requests, want the history and one header", n)
	}
	if r := call(t, s, http.MethodGet, "/desktop/spotify/recent", ""); r.status != http.StatusTooManyRequests {
		t.Errorf("GET recent while waiting: status %d, want 429", r.status)
	}
}

func TestRecentFailures(t *testing.T) {
	s, _ := newService(t, Settings{})
	if r := call(t, s, http.MethodGet, "/desktop/spotify/recent", ""); r.status != http.StatusConflict {
		t.Errorf("without an account: status %d, want 409", r.status)
	}
	api := newFakeSpotify(
		t,
		answer(http.StatusInternalServerError, `{"error":{"status":500,"message":"Server error"}}`),
	)
	s = newRecentService(t, api)
	r := call(t, s, http.MethodGet, "/desktop/spotify/recent", "")
	if r.status != http.StatusBadGateway || strings.TrimSpace(r.body) != "Spotify didn't send what played last" {
		t.Errorf("failed history: status %d, body %q", r.status, r.body)
	}
}

// homeRoutes are the routes that list a section of the home view, with the Web API path each calls.
var homeRoutes = []struct{ route, api string }{
	{"/desktop/spotify/playlists", "/v1/me/playlists"},
	{"/desktop/spotify/saved-albums", "/v1/me/albums"},
	{"/desktop/spotify/saved-shows", "/v1/me/shows"},
	{"/desktop/spotify/top-artists", "/v1/me/top/artists"},
}

func TestHomeRoutesNeedAnAccount(t *testing.T) {
	s, _ := newService(t, Settings{})
	for _, hr := range homeRoutes {
		if r := call(t, s, http.MethodGet, hr.route, ""); r.status != http.StatusConflict {
			t.Errorf("%s without an account: status %d, want 409", hr.route, r.status)
		}
	}
}

func TestHomeRoutesRejectABadOffset(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusOK, `{"items": []}`))
	s := newRecentService(t, api)
	for _, hr := range homeRoutes[:3] {
		for _, offset := range []string{"x", "-1", "1001", "1.5"} {
			if r := call(t, s, http.MethodGet, hr.route+"?offset="+offset, ""); r.status != http.StatusBadRequest {
				t.Errorf("%s offset %q: status %d, want 400", hr.route, offset, r.status)
			}
		}
	}
	if n := len(api.seen()); n != 0 {
		t.Errorf("%d requests for bad input, want none", n)
	}
}

func TestHomeRoutesAnswerAPage(t *testing.T) {
	api := newFakeSpotify(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/me/playlists":
			answer(
				http.StatusOK,
				`{"total": 41, "items": [null, {"uri": "spotify:playlist:0000000000000000000001", "name": "Mine",
				"owner": {"id": "user-1", "display_name": "Me"}, "items": {"total": 7}}]}`,
			)(
				w,
				r,
			)
		case "/v1/me/albums":
			answer(http.StatusOK, `{"total": 1, "items": [null, {"added_at": "2026-01-01T00:00:00Z",
				"album": {"uri": "spotify:album:0000000000000000000001", "name": "Saved"}}, {"album": null}]}`)(w, r)
		case "/v1/me/shows":
			answer(http.StatusOK, `{"total": 1, "items": [null, {"added_at": "2026-01-01T00:00:00Z",
				"show": {"uri": "spotify:show:0000000000000000000006", "name": "Cast", "images": [{"url": "https://i.scdn.co/image/big"}],
				"external_urls": {"spotify": "https://open.spotify.com/show/0000000000000000000006"}}}, {"show": null}]}`)(w, r)
		default:
			answer(
				http.StatusOK,
				`{"total": 1, "items": [{"uri": "spotify:artist:0000000000000000000001", "name": "Artist"}]}`,
			)(
				w,
				r,
			)
		}
	})
	s := newRecentService(t, api)

	r := call(t, s, http.MethodGet, "/desktop/spotify/playlists?offset=20", "")
	if r.status != http.StatusOK || r.header.Get("Cache-Control") != "no-store" {
		t.Fatalf(
			"playlists: status %d, Cache-Control %q; want 200 and no-store",
			r.status,
			r.header.Get("Cache-Control"),
		)
	}
	var pl Page[PlaylistSummary]
	decode(t, r, &pl)
	if len(pl.Items) != 1 || pl.Items[0].Name != "Mine" || pl.Total != 41 || !pl.HasMore || pl.Next != 22 {
		t.Errorf("playlists %+v, want Mine, total 41, more and next 22", pl)
	}

	var al Page[AlbumSummary]
	decode(t, call(t, s, http.MethodGet, "/desktop/spotify/saved-albums", ""), &al)
	if len(al.Items) != 1 || al.Items[0].Name != "Saved" || al.Next != 3 {
		t.Errorf("saved albums %+v, want the one album and next 3", al)
	}

	var sh Page[ShowSummary]
	decode(t, call(t, s, http.MethodGet, "/desktop/spotify/saved-shows?offset=20", ""), &sh)
	wantShow := ShowSummary{
		URI: "spotify:show:0000000000000000000006", Name: "Cast", CoverURL: "https://i.scdn.co/image/big",
		URL: "https://open.spotify.com/show/0000000000000000000006",
	}
	if !reflect.DeepEqual(sh.Items, []ShowSummary{wantShow}) || sh.Total != 1 || sh.HasMore || sh.Next != 23 {
		t.Errorf("saved shows %+v, want the one show and next 23", sh)
	}

	var top topArtistsView
	decode(t, call(t, s, http.MethodGet, "/desktop/spotify/top-artists", ""), &top)
	if top.Unavailable != "" || top.Page == nil || len(top.Page.Items) != 1 || top.Page.Items[0].Name != "Artist" {
		t.Errorf("top artists %+v, want the one artist", top)
	}

	paths := map[string]string{}
	for _, req := range api.seen() {
		paths[req.path] = req.query
	}
	for path, want := range map[string]string{
		"/v1/me/playlists":   "limit=20&offset=20",
		"/v1/me/albums":      "limit=20&offset=0",
		"/v1/me/shows":       "limit=20&offset=20",
		"/v1/me/top/artists": "limit=20&offset=0&time_range=medium_term",
	} {
		if paths[path] != want {
			t.Errorf("Spotify got %s?%s, want ?%s", path, paths[path], want)
		}
	}
}

func TestTopArtistsAsksToReconnectWithoutTheScope(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusOK, `{"items": []}`))
	f := newFakeAccounts(t)
	granted := strings.Join(
		slices.DeleteFunc(slices.Clone(scopes), func(s string) bool { return s == "user-top-read" }),
		" ",
	)
	s, _, _ := newAccountService(t, f, AccountSettings{ClientID: testClientID, Token: validToken(), Scopes: granted})
	s.mu.Lock()
	s.apiBase = api.srv.URL + "/v1"
	s.mu.Unlock()
	r := call(t, s, http.MethodGet, "/desktop/spotify/top-artists", "")
	if r.status != http.StatusOK ||
		r.body != "{\"unavailable\":\"reconnect\",\"page\":{\"items\":[],\"total\":0,\"hasMore\":false,\"next\":0}}\n" {
		t.Errorf("top artists without the scope: status %d, %q", r.status, r.body)
	}
	if n := len(api.seen()); n != 0 {
		t.Errorf("%d requests without the scope, want none", n)
	}
}

// A scope added for another feature, such as the cover upload, must not hide the rows whose own
// scope the sign-in has.
func TestRecentAndTopArtistsNeedOnlyTheirScope(t *testing.T) {
	for _, tc := range []struct{ route, body string }{
		{"/desktop/spotify/recent", recentJSON(playedJSON(1, albumURI(1)))},
		{"/desktop/spotify/top-artists", `{"items": []}`},
	} {
		api := newFakeSpotify(t, answer(http.StatusOK, tc.body))
		f := newFakeAccounts(t)
		granted := strings.Join(
			slices.DeleteFunc(slices.Clone(scopes), func(s string) bool { return s == "ugc-image-upload" }),
			" ",
		)
		s, _, _ := newAccountService(
			t,
			f,
			AccountSettings{ClientID: testClientID, Token: validToken(), Scopes: granted},
		)
		s.mu.Lock()
		s.apiBase = api.srv.URL + "/v1"
		s.mu.Unlock()
		r := call(t, s, http.MethodGet, tc.route, "")
		if r.status != http.StatusOK || strings.Contains(r.body, `"unavailable":"reconnect"`) {
			t.Errorf("%s without an unrelated scope: status %d, %q", tc.route, r.status, r.body)
		}
		if len(api.seen()) == 0 {
			t.Errorf("%s: no request to Spotify, want the rows fetched", tc.route)
		}
	}
}

func TestFollowedArtistsRoute(t *testing.T) {
	const route = "/desktop/spotify/followed-artists"
	api := newFakeSpotify(t, answer(http.StatusOK, `{"artists": {"total": 30, "items": [
		{"uri": "spotify:artist:0000000000000000000001", "name": "Artist"}],
		"next": "https://api.spotify.com/v1/me/following?after=0000000000000000000001",
		"cursors": {"after": "0000000000000000000001"}}}`))
	s := newRecentService(t, api)
	r := call(t, s, http.MethodGet, route+"?after=0000000000000000000000", "")
	if r.status != http.StatusOK || !strings.Contains(r.body, `"unavailable":""`) ||
		!strings.Contains(r.body, `"hasMore":true,"nextCursor":"0000000000000000000001"`) ||
		!strings.Contains(r.body, `"name":"Artist"`) {
		t.Errorf("followed artists: status %d, %q", r.status, r.body)
	}
	if got := api.seen()[0].query; !strings.Contains(got, "after=0000000000000000000000") {
		t.Errorf("Spotify got ?%s, want the cursor passed on", got)
	}
	for _, after := range []string{"x-y", "spotify:artist:1", "a/b"} {
		if r := call(
			t,
			s,
			http.MethodGet,
			route+"?after="+url.QueryEscape(after),
			"",
		); r.status != http.StatusBadRequest {
			t.Errorf("after %q: status %d, want 400", after, r.status)
		}
	}
	if n := len(api.seen()); n != 1 {
		t.Errorf("%d requests, want only the valid one", n)
	}
}

func TestFollowedArtistsNeedAnAccount(t *testing.T) {
	s, _ := newService(t, Settings{})
	if r := call(t, s, http.MethodGet, "/desktop/spotify/followed-artists", ""); r.status != http.StatusConflict {
		t.Errorf("without an account: status %d, want 409", r.status)
	}
}

func TestFollowedArtistsAsksToReconnectWithoutTheScope(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusOK, `{"artists": {"items": []}}`))
	f := newFakeAccounts(t)
	granted := strings.Join(
		slices.DeleteFunc(slices.Clone(scopes), func(s string) bool { return s == "user-follow-read" }),
		" ",
	)
	s, _, _ := newAccountService(t, f, AccountSettings{ClientID: testClientID, Token: validToken(), Scopes: granted})
	s.mu.Lock()
	s.apiBase = api.srv.URL + "/v1"
	s.mu.Unlock()
	r := call(t, s, http.MethodGet, "/desktop/spotify/followed-artists", "")
	if r.status != http.StatusOK ||
		r.body != "{\"unavailable\":\"reconnect\",\"page\":{\"items\":[],\"total\":0,\"hasMore\":false,\"nextCursor\":\"\"}}\n" {
		t.Errorf("followed artists without the scope: status %d, %q", r.status, r.body)
	}
	if n := len(api.seen()); n != 0 {
		t.Errorf("%d requests without the scope, want none", n)
	}
}

func TestFollowedArtistsAnswerErrorsAsTheHomeRoutesDo(t *testing.T) {
	for status, want := range map[int]int{http.StatusForbidden: http.StatusOK, http.StatusNotFound: http.StatusOK, http.StatusInternalServerError: http.StatusBadGateway} {
		s := newRecentService(t, newFakeSpotify(t, answer(status, "")))
		r := call(t, s, http.MethodGet, "/desktop/spotify/followed-artists", "")
		if r.status != want {
			t.Errorf("Spotify answered %d: status %d, want %d", status, r.status, want)
		}
		if want == http.StatusOK &&
			!strings.Contains(r.body, `"page":{"items":[],"total":0,"hasMore":false,"nextCursor":""}`) {
			t.Errorf("Spotify answered %d: %q, want an empty page", status, r.body)
		}
	}
}

// A section Spotify refuses answers an empty page, not an error, so the others still show.
func TestHomeRoutesAnswerAnEmptyPageWhenSpotifyRefuses(t *testing.T) {
	for _, status := range []int{http.StatusForbidden, http.StatusNotFound} {
		api := newFakeSpotify(t, answer(status, ""))
		s := newRecentService(t, api)
		for _, hr := range homeRoutes {
			r := call(t, s, http.MethodGet, hr.route+"?offset=40", "")
			want := `"page":{"items":[],"total":0,"hasMore":false,"next":0}`
			if hr.route != "/desktop/spotify/top-artists" {
				want = `{"items":[],"total":0,"hasMore":false,"next":40}`
			}
			if r.status != http.StatusOK || !strings.Contains(r.body, want) {
				t.Errorf(
					"%s answered %d by Spotify: status %d, %q; want 200 with %s",
					hr.route,
					status,
					r.status,
					r.body,
					want,
				)
			}
		}
	}
}

func TestHomeRoutesFailWhenSpotifyFails(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusInternalServerError, ""))
	s := newRecentService(t, api)
	for _, hr := range homeRoutes {
		if r := call(t, s, http.MethodGet, hr.route, ""); r.status != http.StatusBadGateway {
			t.Errorf("%s: status %d, want 502", hr.route, r.status)
		}
	}
}

func TestHomeRoutesRateLimitHoldsOff(t *testing.T) {
	for _, hr := range homeRoutes {
		api := newFakeSpotify(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "3")
			w.WriteHeader(http.StatusTooManyRequests)
		})
		s := newRecentService(t, api)
		r := call(t, s, http.MethodGet, hr.route, "")
		if r.status != http.StatusTooManyRequests || r.header.Get("Retry-After") != "3" {
			t.Errorf(
				"GET %s: status %d, Retry-After %q; want 429 and 3",
				hr.route,
				r.status,
				r.header.Get("Retry-After"),
			)
		}
		before := len(api.seen())
		if r = call(t, s, http.MethodGet, hr.route, ""); r.status != http.StatusTooManyRequests {
			t.Errorf("GET %s while waiting: status %d, want 429", hr.route, r.status)
		}
		if n := len(api.seen()) - before; n != 0 {
			t.Errorf("%s: %d requests while waiting, want none", hr.route, n)
		}
	}
}

// fakeNames is a name resolver with fixed names, which records the names it is asked for.
type fakeNames struct {
	mu    sync.Mutex
	names map[string]string
	asked map[string]bool
}

func (f *fakeNames) Name(name string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked[name] = true
	if n, ok := f.names[name]; ok {
		return n
	}
	return name
}

func TestStateNamesDevicesFromTheLAN(t *testing.T) {
	const (
		known   = "0123456789abcdef0123456789abcdef01234567"
		unknown = "fedcba9876543210fedcba9876543210fedcba98"
	)
	api := newFakeSpotify(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/me/player":
			answer(
				http.StatusOK,
				`{"is_playing":true,"device":{"id":"dev-1","name":"`+known+`"},"item":{"name":"Song"}}`,
			)(
				w,
				r,
			)
		case "/v1/me/player/devices":
			answer(
				http.StatusOK,
				`{"devices":[{"id":"dev-1","name":"`+known+`"},{"id":"dev-2","name":"Kitchen"},{"id":"dev-3","name":"`+unknown+`"}]}`,
			)(
				w,
				r,
			)
		default:
			answer(http.StatusOK, `{"id":"listener","display_name":null}`)(w, r)
		}
	})
	s, _, _ := newConnectedService(t, validToken(), api)
	names := &fakeNames{names: map[string]string{known: "Living Room"}, asked: map[string]bool{}}
	s.names = names

	// A Soloist reporting the id as its name: the Soloist check compares Spotify's own names.
	ws := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		ctx := r.Context()
		_ = conn.Write(
			ctx,
			websocket.MessageText,
			[]byte(`{"type":"auth_state","logged_in":true,"device_name":"`+known+`"}`),
		)
		for {
			if _, _, err := conn.Read(ctx); err != nil {
				return
			}
		}
	}))
	t.Cleanup(ws.Close)
	body := `{"soloist":{"mode":"connect","addr":"` + strings.TrimPrefix(ws.URL, "http://") + `"}}`
	if r := call(t, s, http.MethodPut, "/desktop/spotify/settings", body); r.status != http.StatusOK {
		t.Fatalf("save settings: status %d: %s", r.status, r.body)
	}

	// Two pages poll the state at once, while the poller stores what it fetches.
	ready := func(st stateView) bool {
		return st.Player != nil && len(st.Devices) == 3 && st.Soloist.Snapshot != nil &&
			st.Soloist.Snapshot.DeviceName != ""
	}
	deadline := time.Now().Add(10 * time.Second)
	states := make([]stateView, 2)
	var wg sync.WaitGroup
	for i := range states {
		wg.Go(func() {
			for time.Now().Before(deadline) {
				r := call(t, s, http.MethodGet, "/desktop/spotify/state", "")
				var st stateView
				if err := json.Unmarshal([]byte(r.body), &st); err != nil {
					t.Errorf("decode %q: %v", r.body, err)
					return
				}
				if ready(st) {
					states[i] = st
					return
				}
				time.Sleep(5 * time.Millisecond)
			}
		})
	}
	wg.Wait()
	for i, st := range states {
		if !ready(st) {
			t.Fatalf("page %d: state never complete: %+v", i, st)
		}
		if st.Player.Device.Name != "Living Room" {
			t.Errorf("page %d: player device %q, want Living Room", i, st.Player.Device.Name)
		}
		want := map[string]string{"dev-1": "Living Room", "dev-2": "Kitchen", "dev-3": unknown}
		for _, d := range st.Devices {
			if d.Name != want[d.ID] {
				t.Errorf("page %d: device %s named %q, want %q", i, d.ID, d.Name, want[d.ID])
			}
			if d.Soloist != (d.ID == "dev-1") {
				t.Errorf("page %d: device %s soloist %v, want only dev-1", i, d.ID, d.Soloist)
			}
		}
	}

	// The poller keeps Spotify's own names.
	s.mu.Lock()
	gen := s.accountGen
	s.mu.Unlock()
	if d := s.poll.snapshot(gen); d.player == nil || d.player.Device.Name != known {
		t.Errorf("poller's player %+v, want the raw name", d.player)
	}
	names.mu.Lock()
	defer names.mu.Unlock()
	if names.asked["Kitchen"] || !names.asked[known] || !names.asked[unknown] {
		t.Errorf("resolver asked for %v, want only the id-like names", names.asked)
	}
}

func TestNameLocal(t *testing.T) {
	for _, tc := range []struct {
		name     string
		mode     soloist.Mode
		reported string
		want     string
	}{
		{"launched under the default name", soloist.ModeLaunch, "Brassy", localName},
		{"launched under a chosen name", soloist.ModeLaunch, "Desk", "Desk"},
		{"run elsewhere", soloist.ModeConnect, "Brassy", "Brassy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			player := &Player{Device: &PlayerDevice{ID: "dev-1", Name: tc.reported}}
			v := stateView{
				Soloist: soloist.Status{
					Mode: tc.mode, DeviceName: tc.reported,
					Snapshot: &soloist.Snapshot{DeviceName: tc.reported},
				},
				Player: player,
				Devices: []Device{
					{ID: "dev-1", Name: tc.reported, Soloist: true},
					{ID: "dev-2", Name: "Kitchen"},
				},
			}
			nameLocal(&v, "Brassy")
			// The page matches the player to the Soloist by these names, so they change together.
			for _, got := range []string{v.Soloist.Snapshot.DeviceName, v.Devices[0].Name, v.Player.Device.Name} {
				if got != tc.want {
					t.Errorf("shown name %q, want %q", got, tc.want)
				}
			}
			if v.Devices[1].Name != "Kitchen" {
				t.Errorf("other device named %q, want Kitchen", v.Devices[1].Name)
			}
			if v.Soloist.DeviceName != tc.reported || player.Device.Name != tc.reported {
				t.Errorf("Spotify's own names changed: status %q, poller %q", v.Soloist.DeviceName, player.Device.Name)
			}
		})
	}

	v := stateView{Soloist: soloist.Status{Mode: soloist.ModeLaunch, DeviceName: "Brassy"}}
	nameLocal(&v, "Brassy")
	if v.Soloist.Snapshot != nil {
		t.Error("a Soloist not connected yet got a snapshot")
	}
}
