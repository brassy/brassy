package spotify

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

// fakeSpotify is the Web API: it records each request and answers with handle.
type fakeSpotify struct {
	srv *httptest.Server

	mu       sync.Mutex
	requests []fakeRequest
	handle   http.HandlerFunc
}

type fakeRequest struct {
	method, path, query, body, auth string
}

func newFakeSpotify(t *testing.T, handle http.HandlerFunc) *fakeSpotify {
	t.Helper()
	f := &fakeSpotify{handle: handle}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.requests = append(f.requests, fakeRequest{r.Method, r.URL.Path, r.URL.RawQuery, string(b), r.Header.Get("Authorization")})
		h := f.handle
		f.mu.Unlock()
		h(w, r)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeSpotify) seen() []fakeRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakeRequest(nil), f.requests...)
}

func (f *fakeSpotify) setHandle(h http.HandlerFunc) {
	f.mu.Lock()
	f.handle = h
	f.mu.Unlock()
}

// answer replies with status and a JSON body, if any.
func answer(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		if body != "" {
			w.Header().Set("Content-Type", "application/json")
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

// validToken is a saved token good for an hour.
func validToken() *oauth2.Token {
	return &oauth2.Token{AccessToken: "access-0", TokenType: "Bearer", RefreshToken: "refresh-0", Expiry: time.Now().Add(time.Hour)}
}

// newConnectedService starts a service signed in with tok, calling the Web API at api.
func newConnectedService(t *testing.T, tok *oauth2.Token, api *fakeSpotify) (*Service, string, *fakeAccounts) {
	t.Helper()
	f := newFakeAccounts(t)
	s, path, _ := newAccountService(t, f, AccountSettings{ClientID: testClientID, Token: tok})
	s.mu.Lock()
	s.apiBase = api.srv.URL + "/v1"
	s.mu.Unlock()
	return s, path, f
}

func mustAPI(t *testing.T, s *Service) *webAPI {
	t.Helper()
	a, _, err := s.webAPI()
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestNothingPlaying(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusNoContent, ""))
	s, _, _ := newConnectedService(t, validToken(), api)
	p, err := mustAPI(t, s).Player(context.Background())
	if err != nil || p != nil {
		t.Fatalf("player %+v, %v; want nil, nil", p, err)
	}
	got := api.seen()[0]
	if got.method != http.MethodGet || got.path != "/v1/me/player" || got.auth != "Bearer access-0" {
		t.Errorf("request %+v, want GET /v1/me/player with the token", got)
	}
}

func TestPlayerIsNormalised(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusOK, `{
		"device": {"id": "dev-1", "name": "Kitchen", "type": "Speaker", "volume_percent": 40, "is_active": true},
		"is_playing": true, "progress_ms": 1234, "shuffle_state": true, "repeat_state": "context",
		"item": {"uri": "spotify:track:t1", "name": "Song", "duration_ms": 200000,
			"external_urls": {"spotify": "https://open.spotify.com/track/t1"},
			"artists": [{"name": "A"}, {"name": "B"}],
			"album": {"name": "Album", "images": [{"url": "https://i.scdn.co/image/big"}, {"url": "https://i.scdn.co/image/small"}]}}
	}`))
	s, _, _ := newConnectedService(t, validToken(), api)
	p, err := mustAPI(t, s).Player(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	vol := 40
	want := &Player{
		Device:  &PlayerDevice{ID: "dev-1", Name: "Kitchen", Type: "Speaker", Volume: &vol},
		Playing: true, PositionMS: 1234, Shuffle: true, Repeat: "context",
		Track: &Track{
			URI: "spotify:track:t1", Name: "Song", Artists: []string{"A", "B"}, Album: "Album",
			CoverURL: "https://i.scdn.co/image/big", DurationMS: 200000, URL: "https://open.spotify.com/track/t1",
		},
	}
	if !reflect.DeepEqual(p, want) {
		t.Errorf("player %+v\nwant %+v", p, want)
	}
}

func TestPlayerDecodesContext(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusOK, `{"is_playing": true, "repeat_state": "off",
		"context": {"type": "album", "uri": "spotify:album:0000000000000000000001", "href": "https://api.spotify.com/v1/albums/0000000000000000000001"}}`))
	s, _, _ := newConnectedService(t, validToken(), api)
	a := mustAPI(t, s)
	p, err := a.Player(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if want := (&PlayerContext{URI: "spotify:album:0000000000000000000001", Type: "album"}); !reflect.DeepEqual(p.Context, want) {
		t.Errorf("context %+v, want %+v", p.Context, want)
	}
	api.setHandle(answer(http.StatusOK, `{"is_playing": true, "repeat_state": "off", "context": null}`))
	if p, err = a.Player(context.Background()); err != nil || p.Context != nil {
		t.Errorf("without a context: %+v, %v; want nil", p, err)
	}
}

func TestEpisodeAndForeignLink(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusOK, `{"is_playing": false, "repeat_state": "off",
		"item": {"uri": "spotify:episode:e1", "name": "Episode", "duration_ms": 60000,
			"external_urls": {"spotify": "https://example.com/e1"},
			"show": {"name": "Show"}, "images": [{"url": "https://i.scdn.co/image/ep"}]}}`))
	s, _, _ := newConnectedService(t, validToken(), api)
	p, err := mustAPI(t, s).Player(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := &Track{URI: "spotify:episode:e1", Name: "Episode", Artists: []string{"Show"}, Album: "Show", CoverURL: "https://i.scdn.co/image/ep", DurationMS: 60000}
	if p.Device != nil || !reflect.DeepEqual(p.Track, want) {
		t.Errorf("player %+v, track %+v; want no device and %+v", p, p.Track, want)
	}
}

func TestQueueDecodesTracksAndEpisodes(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusOK, `{
		"currently_playing": {"uri": "spotify:track:0000000000000000000000", "name": "Now"},
		"queue": [
			{"uri": "spotify:track:0000000000000000000001", "name": "Next", "duration_ms": 200000,
				"external_urls": {"spotify": "https://open.spotify.com/track/0000000000000000000001"},
				"artists": [{"name": "A"}],
				"album": {"name": "Album", "images": [{"url": "https://i.scdn.co/image/big"}]}},
			null,
			{"uri": "spotify:episode:0000000000000000000002", "name": "Episode", "duration_ms": 60000,
				"show": {"name": "Show"}, "images": [{"url": "https://i.scdn.co/image/ep"}]}
		]}`))
	s, _, _ := newConnectedService(t, validToken(), api)
	got, err := mustAPI(t, s).Queue(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []Track{
		{URI: "spotify:track:0000000000000000000001", Name: "Next", Artists: []string{"A"}, Album: "Album",
			CoverURL: "https://i.scdn.co/image/big", DurationMS: 200000, URL: "https://open.spotify.com/track/0000000000000000000001"},
		{URI: "spotify:episode:0000000000000000000002", Name: "Episode", Artists: []string{"Show"}, Album: "Show",
			CoverURL: "https://i.scdn.co/image/ep", DurationMS: 60000},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("queue %+v\nwant %+v", got, want)
	}
	if r := api.seen()[0]; r.method != http.MethodGet || r.path != "/v1/me/player/queue" || r.query != "additional_types=track%2Cepisode" {
		t.Errorf("request %+v, want GET /v1/me/player/queue for tracks and episodes", r)
	}

	// Nothing playing is an empty queue, not an error.
	api.setHandle(answer(http.StatusNoContent, ""))
	if got, err := mustAPI(t, s).Queue(context.Background()); err != nil || got == nil || len(got) != 0 {
		t.Errorf("queue with nothing playing: %+v, %v; want an empty list", got, err)
	}
}

func TestPlayerDeviceRestrictedWithoutVolume(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusOK, `{
		"device": {"id": "dev-1", "name": "Car", "type": "Automobile", "volume_percent": 50,
			"supports_volume": false, "is_restricted": true, "is_active": true},
		"is_playing": true, "repeat_state": "off"
	}`))
	s, _, _ := newConnectedService(t, validToken(), api)
	p, err := mustAPI(t, s).Player(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := &PlayerDevice{ID: "dev-1", Name: "Car", Type: "Automobile", Restricted: true}
	if !reflect.DeepEqual(p.Device, want) {
		t.Errorf("device %+v, want %+v", p.Device, want)
	}
}

func TestDevicesWithoutIDAreRestricted(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusOK, `{"devices": [
		{"id": "dev-1", "name": "Kitchen", "type": "Speaker", "is_active": true, "volume_percent": 30},
		{"id": null, "name": "Car", "type": "Automobile", "volume_percent": null},
		{"id": "dev-2", "name": "TV", "type": "TV", "volume_percent": 20, "supports_volume": false}
	]}`))
	s, _, _ := newConnectedService(t, validToken(), api)
	devs, err := mustAPI(t, s).Devices(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	vol := 30
	want := []Device{
		{ID: "dev-1", Name: "Kitchen", Type: "Speaker", Active: true, Volume: &vol},
		{Name: "Car", Type: "Automobile", Restricted: true},
		{ID: "dev-2", Name: "TV", Type: "TV"},
	}
	if !reflect.DeepEqual(devs, want) {
		t.Errorf("devices %+v, want %+v", devs, want)
	}
}

func TestUnauthorizedDropsTheToken(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusUnauthorized, `{"error":{"status":401,"message":"The access token expired"}}`))
	s, path, _ := newConnectedService(t, validToken(), api)
	if _, err := mustAPI(t, s).Player(context.Background()); !errors.Is(err, ErrDisconnected) {
		t.Fatalf("player: %v, want ErrDisconnected", err)
	}
	if got := load(t, path).Account; got.Token != nil || got.ClientID != testClientID {
		t.Errorf("saved account %+v, want the client ID and no token", got)
	}
	if _, err := s.TokenSource(); !errors.Is(err, ErrDisconnected) {
		t.Errorf("token source: %v, want ErrDisconnected", err)
	}
}

func TestRefusedRefreshDropsTheToken(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusNoContent, ""))
	s, path, f := newConnectedService(t, expiredToken(), api)
	f.mu.Lock()
	f.fail = true
	f.mu.Unlock()
	if _, err := mustAPI(t, s).Player(context.Background()); !errors.Is(err, ErrDisconnected) {
		t.Fatalf("player: %v, want ErrDisconnected", err)
	}
	if got := load(t, path).Account.Token; got != nil {
		t.Errorf("saved token %+v, want none", got)
	}
	if n := len(api.seen()); n != 0 {
		t.Errorf("%d Web API requests, want none", n)
	}
}

func TestForbiddenNeedsPremiumOrAllowlisting(t *testing.T) {
	for _, body := range []string{
		`{"error":{"status":403,"message":"Forbidden"}}`,
		`{"error":{"status":403,"message":"Player command failed: Premium required","reason":"PREMIUM_REQUIRED"}}`,
		``,
	} {
		api := newFakeSpotify(t, answer(http.StatusForbidden, body))
		s, path, _ := newConnectedService(t, validToken(), api)
		if _, err := mustAPI(t, s).Player(context.Background()); !errors.Is(err, ErrForbidden) {
			t.Errorf("%s: %v, want ErrForbidden", body, err)
		}
		if r := call(t, s, http.MethodPost, "/desktop/spotify/player/pause", "{}"); r.status != http.StatusForbidden {
			t.Errorf("%s: pause status %d, want 403", body, r.status)
		}
		if load(t, path).Account.Token == nil {
			t.Errorf("%s: the token was dropped", body)
		}
	}
}

func TestPlayerRefusalIsNotForbidden(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusForbidden, `{"error":{"status":403,"message":"Player command failed: Restriction violated","reason":"NO_NEXT_TRACK"}}`))
	s, _, _ := newConnectedService(t, validToken(), api)
	var pe *PlayerError
	if err := mustAPI(t, s).Next(context.Background()); !errors.As(err, &pe) || pe.Reason != "NO_NEXT_TRACK" {
		t.Errorf("next: %v, want a PlayerError NO_NEXT_TRACK", err)
	}
	api.setHandle(answer(http.StatusNotFound, `{"error":{"status":404,"message":"Player command failed: No active device found","reason":"NO_ACTIVE_DEVICE"}}`))
	r := call(t, s, http.MethodPost, "/desktop/spotify/player/play", "{}")
	if r.status != http.StatusConflict {
		t.Errorf("play without a device: status %d, want 409", r.status)
	}
}

func TestRateLimitSaysRetryAfter(t *testing.T) {
	api := newFakeSpotify(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "3")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	s, _, _ := newConnectedService(t, validToken(), api)
	var rl *RateLimitError
	if _, err := mustAPI(t, s).Devices(context.Background()); !errors.As(err, &rl) || rl.RetryAfter != 3*time.Second {
		t.Errorf("devices: %v, want a RateLimitError of 3s", err)
	}
	r := call(t, s, http.MethodPost, "/desktop/spotify/player/next", "{}")
	if r.status != http.StatusTooManyRequests || r.header.Get("Retry-After") != "3" {
		t.Errorf("next: status %d, Retry-After %q; want 429 and 3", r.status, r.header.Get("Retry-After"))
	}
	// Within the wait, a command is answered without calling Spotify.
	before := len(api.seen())
	r = call(t, s, http.MethodPost, "/desktop/spotify/transfer", `{"deviceId":"dev-1"}`)
	if r.status != http.StatusTooManyRequests || r.header.Get("Retry-After") == "" {
		t.Errorf("transfer while waiting: status %d, Retry-After %q; want 429 with a wait", r.status, r.header.Get("Retry-After"))
	}
	if n := len(api.seen()) - before; n != 0 {
		t.Errorf("%d requests while waiting, want none", n)
	}
	if got := retryAfter("soon"); got != defaultRetryAfter {
		t.Errorf("unreadable Retry-After: %s, want %s", got, defaultRetryAfter)
	}
}

func TestQueueUnauthorizedDropsTheToken(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusUnauthorized, `{"error":{"status":401,"message":"The access token expired"}}`))
	s, path, _ := newConnectedService(t, validToken(), api)
	if _, err := mustAPI(t, s).Queue(context.Background()); !errors.Is(err, ErrDisconnected) {
		t.Fatalf("queue: %v, want ErrDisconnected", err)
	}
	if got := load(t, path).Account.Token; got != nil {
		t.Errorf("saved token %+v, want none", got)
	}
	if r := call(t, s, http.MethodGet, "/desktop/spotify/queue", ""); r.status != http.StatusConflict {
		t.Errorf("GET queue after the token was dropped: status %d, want 409", r.status)
	}
}

func TestQueueRateLimit(t *testing.T) {
	api := newFakeSpotify(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "3")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	s, _, _ := newConnectedService(t, validToken(), api)
	var rl *RateLimitError
	if _, err := mustAPI(t, s).Queue(context.Background()); !errors.As(err, &rl) || rl.RetryAfter != 3*time.Second {
		t.Errorf("queue: %v, want a RateLimitError of 3s", err)
	}
	r := call(t, s, http.MethodGet, "/desktop/spotify/queue", "")
	if r.status != http.StatusTooManyRequests || r.header.Get("Retry-After") != "3" {
		t.Errorf("GET queue: status %d, Retry-After %q; want 429 and 3", r.status, r.header.Get("Retry-After"))
	}
	// Within the wait, the queue is answered without calling Spotify.
	before := len(api.seen())
	r = call(t, s, http.MethodGet, "/desktop/spotify/queue", "")
	if r.status != http.StatusTooManyRequests || r.header.Get("Retry-After") == "" {
		t.Errorf("GET queue while waiting: status %d, Retry-After %q; want 429 with a wait", r.status, r.header.Get("Retry-After"))
	}
	if n := len(api.seen()) - before; n != 0 {
		t.Errorf("%d requests while waiting, want none", n)
	}
}

func TestTransferSendsOneDevice(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusNoContent, ""))
	s, _, _ := newConnectedService(t, validToken(), api)
	for _, body := range []string{`{}`, `{"deviceId":" "}`, `{"deviceId":["a","b"]}`} {
		if r := call(t, s, http.MethodPost, "/desktop/spotify/transfer", body); r.status != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", body, r.status)
		}
	}
	if r := call(t, s, http.MethodPost, "/desktop/spotify/transfer", `{"deviceId":"dev-2","play":true}`); r.status != http.StatusNoContent {
		t.Fatalf("transfer: status %d: %s", r.status, r.body)
	}
	got := api.seen()
	if len(got) != 1 {
		t.Fatalf("%d requests, want 1: %+v", len(got), got)
	}
	want := fakeRequest{http.MethodPut, "/v1/me/player", "", `{"device_ids":["dev-2"],"play":true}`, "Bearer access-0"}
	if got[0] != want {
		t.Errorf("request %+v, want %+v", got[0], want)
	}
}

func TestPlayerActions(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusNoContent, ""))
	s, _, _ := newConnectedService(t, validToken(), api)
	for _, tc := range []struct {
		action, body, method, path, query string
	}{
		{"play", `{}`, http.MethodPut, "/v1/me/player/play", ""},
		{"pause", `{}`, http.MethodPut, "/v1/me/player/pause", ""},
		{"next", `{}`, http.MethodPost, "/v1/me/player/next", ""},
		{"previous", `{}`, http.MethodPost, "/v1/me/player/previous", ""},
		{"seek", `{"positionMs":0}`, http.MethodPut, "/v1/me/player/seek", "position_ms=0"},
		{"volume", `{"volume":55}`, http.MethodPut, "/v1/me/player/volume", "volume_percent=55"},
		{"shuffle", `{"enabled":false}`, http.MethodPut, "/v1/me/player/shuffle", "state=false"},
		{"repeat", `{"mode":"track"}`, http.MethodPut, "/v1/me/player/repeat", "state=track"},
	} {
		before := len(api.seen())
		if r := call(t, s, http.MethodPost, "/desktop/spotify/player/"+tc.action, tc.body); r.status != http.StatusNoContent {
			t.Errorf("%s: status %d: %s", tc.action, r.status, r.body)
			continue
		}
		got := api.seen()[before]
		if got.method != tc.method || got.path != tc.path || got.query != tc.query {
			t.Errorf("%s: sent %s %s?%s, want %s %s?%s", tc.action, got.method, got.path, got.query, tc.method, tc.path, tc.query)
		}
	}
	before := len(api.seen())
	for _, tc := range []struct{ action, body string }{
		{"stop", `{}`},
		{"seek", `{}`},
		{"seek", `{"positionMs":-1}`},
		{"volume", `{}`},
		{"volume", `{"volume":101}`},
		{"shuffle", `{}`},
		{"repeat", `{}`},
		{"repeat", `{"mode":"all"}`},
		{"play", `not json`},
	} {
		if r := call(t, s, http.MethodPost, "/desktop/spotify/player/"+tc.action, tc.body); r.status != http.StatusBadRequest {
			t.Errorf("%s %s: status %d, want 400", tc.action, tc.body, r.status)
		}
	}
	if n := len(api.seen()) - before; n != 0 {
		t.Errorf("%d requests for refused actions, want none", n)
	}
	if r := callAs(t, s, http.MethodPost, "/desktop/spotify/player/play", "{}", "text/plain"); r.status != http.StatusUnsupportedMediaType {
		t.Errorf("text/plain play: status %d, want 415", r.status)
	}
}

func TestActionsWithoutAccount(t *testing.T) {
	s, _ := newService(t, Settings{})
	for _, path := range []string{"/desktop/spotify/player/play", "/desktop/spotify/transfer"} {
		if r := call(t, s, http.MethodPost, path, `{"deviceId":"dev-1"}`); r.status != http.StatusConflict {
			t.Errorf("%s: status %d, want 409", path, r.status)
		}
	}
}
