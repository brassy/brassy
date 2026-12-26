package spotify

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brassy/brassy/desktop/internal/soloist"
)

const madeForYouPath = "/desktop/spotify/made-for-you"

// newPrivateService starts a service with valid tokens of both sign-ins, its switch set to on,
// asking for the private Home at api.
func newPrivateService(t *testing.T, on bool, api *fakeSpotify) *Service {
	t.Helper()
	s, _, _ := newConnectedService(t, validToken(), api)
	s.mu.Lock()
	s.privateAPI = api.srv.URL + "/private"
	s.settings.PrivateHome = on
	s.settings.PrivateToken = privateToken(time.Now().Add(time.Hour))
	s.settings.Account.Scopes = strings.Join(scopes, " ")
	s.mu.Unlock()
	return s
}

func getMadeForYou(t *testing.T, s *Service) madeForYouView {
	t.Helper()
	r := call(t, s, http.MethodGet, madeForYouPath, "")
	if r.status != http.StatusOK {
		t.Fatalf("status %d %s, want 200", r.status, r.body)
	}
	var v madeForYouView
	decode(t, r, &v)
	if v.Items == nil {
		t.Errorf("items is null in %s, want a list", r.body)
	}
	return v
}

func privateCalls(api *fakeSpotify) []fakeRequest {
	var out []fakeRequest
	for _, r := range api.seen() {
		if r.path == "/private" {
			out = append(out, r)
		}
	}
	return out
}

func TestMadeForYouFromPrivateHome(t *testing.T) {
	t.Setenv("TZ", "Europe/Paris")
	t.Setenv(homeHashEnv, "")
	home, err := os.ReadFile(filepath.Join("testdata", "private-home.json"))
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var header http.Header
	api := newFakeSpotify(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		header = r.Header.Clone()
		mu.Unlock()
		answer(http.StatusOK, string(home))(w, r)
	})
	got := getMadeForYou(t, newPrivateService(t, true, api))
	want := madeForYouView{Items: []PlaylistSummary{
		{
			URI: "spotify:playlist:0000000000000000000001", Name: "Test Mix 1",
			CoverURL: "https://img.test/mix-1", Owner: "Spotify", SpotifyOwned: true,
		},
		{
			URI: "spotify:playlist:0000000000000000000003", Name: "Test Mix 2",
			CoverURL: "https://img.test/mix-2", Owner: "Spotify", SpotifyOwned: true,
		},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}

	calls := privateCalls(api)
	if len(calls) != 1 || calls[0].method != http.MethodPost || calls[0].auth != "Bearer private-access-0" {
		t.Fatalf("private calls %+v, want one POST with the private token", calls)
	}
	var body, wantBody any
	if err := json.Unmarshal([]byte(calls[0].body), &body); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(`{
		"operationName": "home",
		"variables": {
			"timeZone": "Europe/Paris", "facet": "", "sectionItemsLimit": 10,
			"homeEndUserIntegration": "INTEGRATION_DESKTOP", "includeHomeChapterVideoCards": false,
			"includeEpisodeContentRatingsV2": false, "sp_t": ""
		},
		"extensions": {"persistedQuery": {"version": 1, "sha256Hash": "`+homeHash+`"}}
	}`), &wantBody); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(body, wantBody) {
		t.Errorf("body %s, want %v", calls[0].body, wantBody)
	}
	mu.Lock()
	defer mu.Unlock()
	for k, v := range map[string]string{
		"App-Platform":        "Win32",
		"Spotify-App-Version": "1.3.14.3042",
		"User-Agent":          "Spotify/1.3.14.3042",
		"Accept-Language":     "",
	} {
		if header.Get(k) != v {
			t.Errorf("header %s %q, want %q", k, header.Get(k), v)
		}
	}
}

func TestPrivateHomeSections(t *testing.T) {
	section := func(title string) string {
		return `{"data":{"title":` + title + `},"sectionItems":{"items":[{"content":{"data":
			{"__typename":"Playlist","uri":"spotify:playlist:p1","name":"P"}}}]}}`
	}
	for _, tc := range []struct {
		name, sections string
		want           int
	}{
		{"none made for the account", section(`{"transformedLabel":"Ready-made for parties"}`), 0},
		{"no sections", "", 0},
		{"a section without a title", section("null"), 0},
		{"the untransformed title", section(`{"translatedBaseText":"MADE FOR YOU"}`), 1},
		{"the first of two", section(`{"transformedLabel":"Made for A"}`) + "," +
			section(`{"transformedLabel":"Made for B"}`), 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := newFakeSpotify(t, answer(http.StatusOK,
				`{"data":{"home":{"sectionContainer":{"sections":{"items":[`+tc.sections+`]}}}}}`))
			got := getMadeForYou(t, newPrivateService(t, true, api))
			if got.Unavailable != "" || len(got.Items) != tc.want {
				t.Errorf("got %+v, want %d items", got, tc.want)
			}
		})
	}
}

// Nothing the private API answers may drop either sign-in or hold the Web API off.
func TestPrivateHomeFailures(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"401", http.StatusUnauthorized, `{"error":{"message":"bad token private-access-0"}}`, privateRefused},
		{"403", http.StatusForbidden, ``, privateRefused},
		{"a 403 over the cap", http.StatusForbidden, strings.Repeat(" ", maxPrivateAnswer+1), privateRefused},
		{"429", http.StatusTooManyRequests, ``, privateFailed},
		{"500", http.StatusInternalServerError, `<html>`, privateFailed},
		{"GraphQL errors", http.StatusOK, `{"errors":[{"message":"PersistedQueryNotFound"}],"data":null}`, privateFailed},
		{"no home", http.StatusOK, `{"data":null}`, privateFailed},
		{"not JSON", http.StatusOK, `<html>`, privateFailed},
		{"another shape", http.StatusOK, `{"data":{"home":{"sectionContainer":[]}}}`, privateFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := newFakeSpotify(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Retry-After", "60")
				answer(tc.status, tc.body)(w, r)
			})
			s := newPrivateService(t, true, api)
			s.mu.Lock()
			gen := s.accountGen
			s.mu.Unlock()
			if got := getMadeForYou(t, s); got.Unavailable != tc.want || len(got.Items) != 0 {
				t.Errorf("got %+v, want %q and no items", got, tc.want)
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			if tok := s.settings.Account.Token; tok == nil || tok.AccessToken != "access-0" || s.accountGen != gen {
				t.Errorf("token %v, generation %d; want the token kept at generation %d", tok != nil, s.accountGen, gen)
			}
			if tok := s.settings.PrivateToken; tok == nil || tok.AccessToken != "private-access-0" {
				t.Error("the private API's token was dropped")
			}
			if d := s.poll.heldFor(); d != 0 {
				t.Errorf("the Web API is held off for %s", d)
			}
		})
	}
}

// The error is what the app logs, so it has Spotify's message and never the token.
func TestPrivateHomeErrors(t *testing.T) {
	for _, tc := range []struct {
		status     int
		body, want string
	}{
		{http.StatusOK, `{"errors":[{"message":"PersistedQueryNotFound"},{"message":"other"}]}`, "status 200: PersistedQueryNotFound; other"},
		{http.StatusUnauthorized, `{"error":"bad token access-0"}`, `status 401: {"error":"bad token <token>"}`},
		{http.StatusOK, strings.Repeat(" ", maxPrivateAnswer+1), "the answer is over 8388608 bytes"},
	} {
		api := newFakeSpotify(t, answer(tc.status, tc.body))
		_, err := fetchPrivateHome(context.Background(), api.srv.URL, "access-0")
		if err == nil || !strings.HasSuffix(err.Error(), tc.want) || strings.Contains(err.Error(), "access-0") {
			t.Errorf("status %d: error %v, want …%s", tc.status, err, tc.want)
		}
	}
}

func TestPrivateHomeOffSendsNothing(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusOK, `{}`))
	s := newPrivateService(t, false, api)
	if got := getMadeForYou(t, s); got.Unavailable != privateOff {
		t.Errorf("got %+v, want off", got)
	}
	if calls := api.seen(); len(calls) != 0 {
		t.Errorf("sent %+v, want nothing", calls)
	}
}

func TestPrivateHomeNeedsASignIn(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusOK, `{}`))
	s := newPrivateService(t, true, api)
	s.mu.Lock()
	s.settings.PrivateToken = nil
	s.mu.Unlock()
	if got := getMadeForYou(t, s); got.Unavailable != privateSignIn {
		t.Errorf("only the account's sign-in: got %+v, want signin", got)
	}

	newFakeDevice(t, s, "invalid_grant")
	s.mu.Lock()
	s.settings.PrivateToken = privateToken(time.Now().Add(-time.Minute))
	s.mu.Unlock()
	if got := getMadeForYou(t, s); got.Unavailable != privateSignIn {
		t.Errorf("a refused refresh: got %+v, want signin", got)
	}
	if calls := privateCalls(api); len(calls) != 0 {
		t.Errorf("sent %+v, want nothing without a private token", calls)
	}
}

func TestHomeHashFromTheEnvironment(t *testing.T) {
	for env, want := range map[string]string{" 0123abcd ": "0123abcd", "  ": homeHash} {
		t.Setenv(homeHashEnv, env)
		api := newFakeSpotify(t, answer(http.StatusOK, `{}`))
		getMadeForYou(t, newPrivateService(t, true, api))
		calls := privateCalls(api)
		if len(calls) != 1 || !strings.Contains(calls[0].body, `"sha256Hash":"`+want+`"`) {
			t.Errorf("%q: calls %+v, want one with the hash %s", env, calls, want)
		}
	}
}

func TestSavePrivateHomeAlone(t *testing.T) {
	saved := Settings{Soloist: SoloistSettings{Mode: soloist.ModeOff, DeviceName: "Study"}}
	s, path := newService(t, saved)
	runner := s.currentRunner()
	for _, on := range []bool{true, false} {
		body, want := `{"privateHome":false}`, saved
		if on {
			body = `{"privateHome":true}`
			want.PrivateHome = true
		}
		var v settingsView
		decode(t, call(t, s, http.MethodPut, "/desktop/spotify/settings", body), &v)
		if v.PrivateHome != on {
			t.Errorf("%s: answered %v", body, v.PrivateHome)
		}
		if got := load(t, path); got != want {
			t.Errorf("%s: saved %+v, want %+v", body, got, want)
		}
	}
	if s.currentRunner() != runner {
		t.Error("saving the switch restarted Soloist")
	}
	call(t, s, http.MethodPut, "/desktop/spotify/settings", `{"privateHome":true}`)
	call(t, s, http.MethodPut, "/desktop/spotify/settings", `{"account":{"clientId":"<client-id>"}}`)
	if !load(t, path).PrivateHome {
		t.Error("a save without the switch turned it off")
	}
}

func TestTimeZone(t *testing.T) {
	dir := t.TempDir()
	link := func(name, target string) string {
		p := filepath.Join(dir, name)
		if err := os.Symlink(target, p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	mac := link("mac", "/var/db/timezone/zoneinfo/America/Argentina/Ushuaia")
	for _, tc := range []struct{ tz, localtime, want string }{
		{"Asia/Tokyo", mac, "Asia/Tokyo"},
		{"", mac, "America/Argentina/Ushuaia"},
		{"", link("other", "/etc/elsewhere"), "UTC"},
		{"", filepath.Join(dir, "missing"), "UTC"},
	} {
		t.Setenv("TZ", tc.tz)
		if got := timeZone(tc.localtime); got != tc.want {
			t.Errorf("TZ %q, %s: %q, want %q", tc.tz, tc.localtime, got, tc.want)
		}
	}
}
