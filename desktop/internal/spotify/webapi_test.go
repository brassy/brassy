package spotify

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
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
		f.requests = append(
			f.requests,
			fakeRequest{r.Method, r.URL.Path, r.URL.RawQuery, string(b), r.Header.Get("Authorization")},
		)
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
	return &oauth2.Token{
		AccessToken:  "access-0",
		TokenType:    "Bearer",
		RefreshToken: "refresh-0",
		Expiry:       time.Now().Add(time.Hour),
	}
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
			URI:        "spotify:track:t1",
			Name:       "Song",
			Artists:    []string{"A", "B"},
			ArtistURIs: []string{"", ""},
			Album:      "Album",
			CoverURL:   "https://i.scdn.co/image/big",
			DurationMS: 200000,
			URL:        "https://open.spotify.com/track/t1",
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
	if want := (&PlayerContext{URI: "spotify:album:0000000000000000000001", Type: "album"}); !reflect.DeepEqual(
		p.Context,
		want,
	) {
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
	want := &Track{
		URI:        "spotify:episode:e1",
		Name:       "Episode",
		Artists:    []string{"Show"},
		Album:      "Show",
		CoverURL:   "https://i.scdn.co/image/ep",
		DurationMS: 60000,
	}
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
		{
			URI:        "spotify:track:0000000000000000000001",
			Name:       "Next",
			Artists:    []string{"A"},
			ArtistURIs: []string{""},
			Album:      "Album",
			CoverURL:   "https://i.scdn.co/image/big",
			DurationMS: 200000,
			URL:        "https://open.spotify.com/track/0000000000000000000001",
		},
		{
			URI: "spotify:episode:0000000000000000000002", Name: "Episode", Artists: []string{"Show"}, Album: "Show",
			CoverURL: "https://i.scdn.co/image/ep", DurationMS: 60000,
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("queue %+v\nwant %+v", got, want)
	}
	if r := api.seen()[0]; r.method != http.MethodGet || r.path != "/v1/me/player/queue" ||
		r.query != "additional_types=track%2Cepisode" {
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
	api := newFakeSpotify(
		t,
		answer(http.StatusUnauthorized, `{"error":{"status":401,"message":"The access token expired"}}`),
	)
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
	api := newFakeSpotify(
		t,
		answer(
			http.StatusForbidden,
			`{"error":{"status":403,"message":"Player command failed: Restriction violated","reason":"NO_NEXT_TRACK"}}`,
		),
	)
	s, _, _ := newConnectedService(t, validToken(), api)
	var pe *PlayerError
	if err := mustAPI(t, s).Next(context.Background()); !errors.As(err, &pe) || pe.Reason != "NO_NEXT_TRACK" {
		t.Errorf("next: %v, want a PlayerError NO_NEXT_TRACK", err)
	}
	api.setHandle(
		answer(
			http.StatusNotFound,
			`{"error":{"status":404,"message":"Player command failed: No active device found","reason":"NO_ACTIVE_DEVICE"}}`,
		),
	)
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
		t.Errorf(
			"transfer while waiting: status %d, Retry-After %q; want 429 with a wait",
			r.status,
			r.header.Get("Retry-After"),
		)
	}
	if n := len(api.seen()) - before; n != 0 {
		t.Errorf("%d requests while waiting, want none", n)
	}
	if got := retryAfter("soon"); got != defaultRetryAfter {
		t.Errorf("unreadable Retry-After: %s, want %s", got, defaultRetryAfter)
	}
}

func TestQueueUnauthorizedDropsTheToken(t *testing.T) {
	api := newFakeSpotify(
		t,
		answer(http.StatusUnauthorized, `{"error":{"status":401,"message":"The access token expired"}}`),
	)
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
		t.Errorf(
			"GET queue while waiting: status %d, Retry-After %q; want 429 with a wait",
			r.status,
			r.header.Get("Retry-After"),
		)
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
	if r := call(
		t,
		s,
		http.MethodPost,
		"/desktop/spotify/transfer",
		`{"deviceId":"dev-2","play":true}`,
	); r.status != http.StatusNoContent {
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

// A setting command that met a server error is sent once more; a skip, a refusal or a second
// failure is not.
func TestSettingCommandsTryAgainOnce(t *testing.T) {
	failing := answer(http.StatusInternalServerError, `{"error":{"status":500,"message":"Server error"}}`)
	var fails int
	var mu sync.Mutex
	api := newFakeSpotify(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		fail := fails > 0
		if fail {
			fails--
		}
		mu.Unlock()
		if fail {
			failing(w, r)
			return
		}
		answer(http.StatusNoContent, "")(w, r)
	})
	s, _, _ := newConnectedService(t, validToken(), api)
	setFails := func(n int) {
		mu.Lock()
		fails = n
		mu.Unlock()
	}
	for _, tc := range []struct {
		action, body string
		fails        int
		status, sent int
	}{
		{"pause", `{}`, 1, http.StatusNoContent, 2},
		{"volume", `{"volume":30}`, 1, http.StatusNoContent, 2},
		{"pause", `{}`, 2, http.StatusBadGateway, 2},
		{"next", `{}`, 1, http.StatusBadGateway, 1},
	} {
		setFails(tc.fails)
		before := len(api.seen())
		r := call(t, s, http.MethodPost, "/desktop/spotify/player/"+tc.action, tc.body)
		if n := len(api.seen()) - before; r.status != tc.status || n != tc.sent {
			t.Errorf("%s failing %d times: status %d after %d requests, want %d after %d",
				tc.action, tc.fails, r.status, n, tc.status, tc.sent)
		}
	}
	setFails(0)
	api.setHandle(answer(
		http.StatusForbidden,
		`{"error":{"status":403,"message":"Player command failed: Restriction violated","reason":"UNKNOWN"}}`,
	))
	before := len(api.seen())
	if r := call(t, s, http.MethodPost, "/desktop/spotify/player/pause", "{}"); r.status != http.StatusConflict ||
		len(api.seen())-before != 1 {
		t.Errorf("refused pause: status %d after %d requests, want 409 after 1", r.status, len(api.seen())-before)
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
		if r := call(
			t,
			s,
			http.MethodPost,
			"/desktop/spotify/player/"+tc.action,
			tc.body,
		); r.status != http.StatusNoContent {
			t.Errorf("%s: status %d: %s", tc.action, r.status, r.body)
			continue
		}
		got := api.seen()[before]
		if got.method != tc.method || got.path != tc.path || got.query != tc.query {
			t.Errorf(
				"%s: sent %s %s?%s, want %s %s?%s",
				tc.action,
				got.method,
				got.path,
				got.query,
				tc.method,
				tc.path,
				tc.query,
			)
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
		if r := call(
			t,
			s,
			http.MethodPost,
			"/desktop/spotify/player/"+tc.action,
			tc.body,
		); r.status != http.StatusBadRequest {
			t.Errorf("%s %s: status %d, want 400", tc.action, tc.body, r.status)
		}
	}
	if n := len(api.seen()) - before; n != 0 {
		t.Errorf("%d requests for refused actions, want none", n)
	}
	if r := callAs(
		t,
		s,
		http.MethodPost,
		"/desktop/spotify/player/play",
		"{}",
		"text/plain",
	); r.status != http.StatusUnsupportedMediaType {
		t.Errorf("text/plain play: status %d, want 415", r.status)
	}
}

func TestPlayInContext(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusNoContent, ""))
	s, _, _ := newConnectedService(t, validToken(), api)
	const track = "spotify:track:0000000000000000000002"
	const album = "spotify:album:0000000000000000000001"
	body := `{"contextUri":"` + album + `","offsetUri":"` + track + `"}`
	if r := call(t, s, http.MethodPost, "/desktop/spotify/player/play", body); r.status != http.StatusNoContent {
		t.Fatalf("play in context: status %d: %s", r.status, r.body)
	}
	got := api.seen()
	if len(got) != 1 {
		t.Fatalf("%d requests, want 1: %+v", len(got), got)
	}
	want := `{"context_uri":"` + album + `","offset":{"uri":"` + track + `"}}`
	if got[0].method != http.MethodPut || got[0].path != "/v1/me/player/play" || got[0].body != want {
		t.Errorf("request %+v, want PUT /v1/me/player/play with %s", got[0], want)
	}

	// Plain play sends no body.
	before := len(api.seen())
	if r := call(t, s, http.MethodPost, "/desktop/spotify/player/play", `{}`); r.status != http.StatusNoContent {
		t.Fatalf("plain play: status %d: %s", r.status, r.body)
	}
	if got := api.seen()[before]; got.body != "" {
		t.Errorf("plain play sent body %q, want none", got.body)
	}

	before = len(api.seen())
	for _, body := range []string{
		`{"offsetUri":"` + track + `"}`,
		`{"trackUri":"` + track + `","contextUri":"` + album + `"}`,
		`{"trackUri":"` + track + `","offsetUri":"` + track + `"}`,
		`{"trackUri":"spotify:album:0000000000000000000001"}`,
		`{"trackUri":"spotify:track:"}`,
		`{"nextUris":["` + track + `"]}`,
		`{"trackUri":"` + track + `","nextUris":["spotify:album:0000000000000000000001"]}`,
		`{"trackUri":"` + track + `","nextUris":["` + track + strings.Repeat(`","`+track, 99) + `"]}`,
		`{"contextUri":"http://example.com","offsetUri":"` + track + `"}`,
		`{"contextUri":"spotify:","offsetUri":"` + track + `"}`,
		`{"contextUri":"` + album + `","offsetUri":"spotify:album:0000000000000000000001"}`,
		`{"contextUri":"` + album + `","offsetUri":"track:1"}`,
	} {
		if r := call(t, s, http.MethodPost, "/desktop/spotify/player/play", body); r.status != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", body, r.status)
		}
	}
	if n := len(api.seen()) - before; n != 0 {
		t.Errorf("%d requests for refused plays, want none", n)
	}
}

func TestPlayTrackAndBareContext(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusNoContent, ""))
	s, _, _ := newConnectedService(t, validToken(), api)
	const track = "spotify:track:0000000000000000000002"
	const artist = "spotify:artist:0000000000000000000003"
	for i, tc := range []struct{ body, query, want, target string }{
		{`{"trackUri":"` + track + `"}`, "", `{"uris":["` + track + `"]}`, ""},
		{
			`{"trackUri":"` + track + `","nextUris":["spotify:track:2","spotify:track:3"]}`, "",
			`{"uris":["` + track + `","spotify:track:2","spotify:track:3"]}`, "",
		},
		{`{"trackUri":"` + track + `","deviceId":" dev 1 "}`, "device_id=dev+1", `{"uris":["` + track + `"]}`, "dev 1"},
		{`{"contextUri":"` + artist + `"}`, "", `{"context_uri":"` + artist + `"}`, ""},
		{`{"contextUri":"` + artist + `","deviceId":"dev-2"}`, "device_id=dev-2", `{"context_uri":"` + artist + `"}`, "dev-2"},
	} {
		if r := call(t, s, http.MethodPost, "/desktop/spotify/player/play", tc.body); r.status != http.StatusNoContent {
			t.Fatalf("%s: status %d: %s", tc.body, r.status, r.body)
		}
		got := api.seen()
		if len(got) != i+1 {
			t.Fatalf("%s: %d requests, want %d", tc.body, len(got), i+1)
		}
		g := got[i]
		if g.method != http.MethodPut || g.path != "/v1/me/player/play" || g.query != tc.query || g.body != tc.want {
			t.Errorf("%s: request %+v, want PUT /v1/me/player/play ?%s with %s", tc.body, g, tc.query, tc.want)
		}
		// The poller waits for the device a play starts on.
		s.poll.mu.Lock()
		target := s.poll.settle.target
		s.poll.mu.Unlock()
		if target != tc.target {
			t.Errorf("%s: poller target %q, want %q", tc.body, target, tc.target)
		}
	}
}

func TestPlayFromAPosition(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusNoContent, ""))
	s, _, _ := newConnectedService(t, validToken(), api)
	const track = "spotify:track:0000000000000000000002"
	const album = "spotify:album:0000000000000000000001"
	for i, tc := range []struct{ body, want string }{
		{
			`{"contextUri":"` + album + `","offsetUri":"` + track + `","positionMs":61000,"deviceId":"d"}`,
			`{"context_uri":"` + album + `","offset":{"uri":"` + track + `"},"position_ms":61000}`,
		},
		{`{"trackUri":"` + track + `","positionMs":5}`, `{"uris":["` + track + `"],"position_ms":5}`},
		{`{"trackUri":"` + track + `","positionMs":0}`, `{"uris":["` + track + `"]}`},
	} {
		if r := call(t, s, http.MethodPost, "/desktop/spotify/player/play", tc.body); r.status != http.StatusNoContent {
			t.Fatalf("%s: status %d: %s", tc.body, r.status, r.body)
		}
		if got := api.seen()[i]; got.body != tc.want {
			t.Errorf("%s: sent %s, want %s", tc.body, got.body, tc.want)
		}
	}
	before := len(api.seen())
	for _, body := range []string{
		`{"positionMs":1000}`,
		`{"positionMs":0}`,
		`{"positionMs":1000,"deviceId":"d"}`,
		`{"trackUri":"` + track + `","positionMs":-1}`,
	} {
		if r := call(t, s, http.MethodPost, "/desktop/spotify/player/play", body); r.status != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", body, r.status)
		}
	}
	if n := len(api.seen()) - before; n != 0 {
		t.Errorf("%d requests for refused plays, want none", n)
	}
}

func TestPlayInContextOnADevice(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusNoContent, ""))
	s, _, _ := newConnectedService(t, validToken(), api)
	const track = "spotify:track:0000000000000000000002"
	const album = "spotify:album:0000000000000000000001"
	ctxBody := `{"contextUri":"` + album + `","offsetUri":"` + track + `"`
	if r := call(
		t,
		s,
		http.MethodPost,
		"/desktop/spotify/player/play",
		ctxBody+`,"deviceId":" dev 1 "}`,
	); r.status != http.StatusNoContent {
		t.Fatalf("play on a device: status %d: %s", r.status, r.body)
	}
	s.poll.mu.Lock()
	target := s.poll.settle.target
	s.poll.mu.Unlock()
	if target != "dev 1" {
		t.Errorf("poller target %q, want dev 1", target)
	}
	// Another action given a deviceId ignores it and sets no target.
	if r := call(
		t,
		s,
		http.MethodPost,
		"/desktop/spotify/player/pause",
		`{"deviceId":"dev-9"}`,
	); r.status != http.StatusNoContent {
		t.Fatalf("pause: status %d: %s", r.status, r.body)
	}
	s.poll.mu.Lock()
	target = s.poll.settle.target
	s.poll.mu.Unlock()
	if target != "" {
		t.Errorf("poller target %q after pause, want none", target)
	}
	if r := call(t, s, http.MethodPost, "/desktop/spotify/player/play", ctxBody+`}`); r.status != http.StatusNoContent {
		t.Fatalf("play without a device: status %d: %s", r.status, r.body)
	}
	got := api.seen()
	if len(got) != 3 {
		t.Fatalf("%d requests, want 3: %+v", len(got), got)
	}
	if got[0].query != "device_id=dev+1" {
		t.Errorf("query %q, want device_id=dev+1", got[0].query)
	}
	if got[2].query != "" {
		t.Errorf("query %q without a device, want none", got[2].query)
	}
	// A plain play can't take a device.
	before := len(api.seen())
	if r := call(
		t,
		s,
		http.MethodPost,
		"/desktop/spotify/player/play",
		`{"deviceId":"dev-1"}`,
	); r.status != http.StatusBadRequest {
		t.Errorf("plain play with a device: status %d, want 400", r.status)
	}
	if n := len(api.seen()) - before; n != 0 {
		t.Errorf("%d requests for the refused play, want none", n)
	}
}

func TestActionsWithoutAccount(t *testing.T) {
	s, _ := newService(t, Settings{})
	for path, body := range map[string]string{
		"/desktop/spotify/player/play": `{}`,
		"/desktop/spotify/transfer":    `{"deviceId":"dev-1"}`,
	} {
		if r := call(t, s, http.MethodPost, path, body); r.status != http.StatusConflict {
			t.Errorf("%s: status %d, want 409", path, r.status)
		}
	}
}

// trackJSON is n album track objects from from, the shape GET /albums/{id}/tracks lists.
func trackJSON(from, n int) string {
	items := make([]string, n)
	for i := range items {
		items[i] = fmt.Sprintf(
			`{"uri": "spotify:track:%022d", "name": "Track %d", "duration_ms": 1000, "artists": [{"name": "A"}]}`,
			from+i,
			from+i,
		)
	}
	return strings.Join(items, ",")
}

// pageJSON is a page of items from offset of total, with a next link while more follow.
func pageJSON(items string, offset, n, total int) string {
	next := "null"
	if offset+n < total {
		next = `"https://api.spotify.com/v1/next"`
	}
	return fmt.Sprintf(`{"items": [%s], "next": %s, "total": %d}`, items, next, total)
}

func TestAlbumTakesTwoPagesWithItsCover(t *testing.T) {
	api := newFakeSpotify(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/albums/0000000000000000000001":
			answer(http.StatusOK, `{"name": "Album", "total_tracks": 60, "release_date": "2001-02-03",
				"copyrights": [{"text": "2001 Example Records", "type": "C"}, {"text": "(P) 2001 Example", "type": "P"}],
				"external_urls": {"spotify": "https://open.spotify.com/album/0000000000000000000001"},
				"images": [{"url": "https://i.scdn.co/image/big"}, {"url": "https://i.scdn.co/image/small"}],
				"artists": [{"name": "A"}, {"name": "B"}],
				"tracks": `+pageJSON(trackJSON(0, 50), 0, 50, 60)+`}`)(w, r)
		case "/v1/albums/0000000000000000000001/tracks":
			answer(http.StatusOK, pageJSON(trackJSON(50, 10), 50, 10, 60))(w, r)
		default:
			answer(http.StatusNotFound, "")(w, r)
		}
	})
	s, _, _ := newConnectedService(t, validToken(), api)
	got, err := mustAPI(t, s).Album(context.Background(), "0000000000000000000001")
	if err != nil {
		t.Fatal(err)
	}
	if got.URI != "spotify:album:0000000000000000000001" || got.Type != "album" || got.Name != "Album" ||
		got.Owner != "A, B" || got.CoverURL != "https://i.scdn.co/image/big" ||
		got.URL != "https://open.spotify.com/album/0000000000000000000001" || got.Total != 60 || got.Unavailable != "" {
		t.Errorf("header %+v", got)
	}
	if want := []Copyright{
		{Text: "2001 Example Records", Type: "C"}, {Text: "(P) 2001 Example", Type: "P"},
	}; got.ReleaseDate != "2001-02-03" || !slices.Equal(got.Copyrights, want) {
		t.Errorf("released %q, copyrights %+v", got.ReleaseDate, got.Copyrights)
	}
	if len(got.Tracks) != 60 {
		t.Fatalf("%d tracks, want 60", len(got.Tracks))
	}
	for i, tr := range got.Tracks {
		if tr.URI != fmt.Sprintf("spotify:track:%022d", i) || tr.Album != "Album" ||
			tr.CoverURL != "https://i.scdn.co/image/big" {
			t.Errorf("track %d: %+v, want it in order with the album and its cover", i, tr)
		}
	}
	reqs := api.seen()
	if len(reqs) != 2 || reqs[1].path != "/v1/albums/0000000000000000000001/tracks" || reqs[0].query != "" ||
		reqs[1].query != "limit=50&offset=50" {
		t.Errorf("requests %+v, want the album, then its tracks from 50, with no market", reqs)
	}
}

func TestPlaylistReadsItems(t *testing.T) {
	api := newFakeSpotify(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/playlists/0000000000000000000002":
			answer(http.StatusOK, `{"name": "Mix", "owner": {"id": "user-1", "display_name": null},
				"external_urls": {"spotify": "https://open.spotify.com/playlist/0000000000000000000002"},
				"images": [{"url": "https://i.scdn.co/image/mosaic"}], "items": {"total": 3}}`)(w, r)
		case "/v1/playlists/0000000000000000000002/items":
			answer(http.StatusOK, `{"items": [
				{"item": {"uri": "spotify:track:0000000000000000000003", "name": "Song", "duration_ms": 200000, "explicit": true,
					"linked_from": {"uri": "spotify:track:0000000000000000000005"},
					"artists": [{"uri": "spotify:artist:0000000000000000000006", "name": "A"}],
					"album": {"uri": "spotify:album:0000000000000000000007", "name": "Album", "images": [{"url": "https://i.scdn.co/image/big"}]}}},
				{"item": null},
				{"item": {"uri": "spotify:episode:0000000000000000000004", "name": "Episode", "duration_ms": 60000,
					"show": {"name": "Show"}, "images": [{"url": "https://i.scdn.co/image/ep"}]}}
			], "next": null, "total": 3}`)(w, r)
		default:
			answer(http.StatusNotFound, "")(w, r)
		}
	})
	s, _, _ := newConnectedService(t, validToken(), api)
	got, err := mustAPI(t, s).Playlist(context.Background(), "0000000000000000000002")
	if err != nil {
		t.Fatal(err)
	}
	want := &PlayingContext{
		URI:      "spotify:playlist:0000000000000000000002",
		Type:     "playlist",
		Name:     "Mix",
		Owner:    "user-1",
		OwnerID:  "user-1",
		CoverURL: "https://i.scdn.co/image/mosaic",
		URL:      "https://open.spotify.com/playlist/0000000000000000000002",
		Total:    3,
		Tracks: []Track{
			{
				URI:     "spotify:track:0000000000000000000003",
				Name:    "Song",
				Artists: []string{"A"},
				Album:   "Album",
				ArtistURIs: []string{
					"spotify:artist:0000000000000000000006",
				},
				AlbumURI:   "spotify:album:0000000000000000000007",
				CoverURL:   "https://i.scdn.co/image/big",
				DurationMS: 200000,
				Explicit:   true,
				LinkedFrom: "spotify:track:0000000000000000000005",
			},
			{
				URI:        "spotify:episode:0000000000000000000004",
				Name:       "Episode",
				Artists:    []string{"Show"},
				Album:      "Show",
				CoverURL:   "https://i.scdn.co/image/ep",
				DurationMS: 60000,
			},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("playlist %+v\nwant %+v", got, want)
	}
	reqs := api.seen()
	if len(reqs) != 2 || !strings.Contains(reqs[0].query, "fields=") ||
		reqs[1].query != "additional_types=track%2Cepisode&limit=50&market=from_token&offset=0" {
		t.Errorf(
			"requests %+v, want the playlist's fields, then its tracks and episodes relinked for the account's market",
			reqs,
		)
	}
}

func TestPlaylistContextCarriesItsSettingsAndCompleteness(t *testing.T) {
	const id = "0000000000000000000002"
	item := func(i int) string {
		return fmt.Sprintf(`{"item": {"uri": "spotify:track:%022d", "name": "T"}}`, i)
	}
	for _, tc := range []struct {
		name     string
		total    int
		items    func(offset int) string
		complete bool
	}{
		{"every item listed", 2, func(int) string { return item(1) + "," + item(2) }, true},
		{"an item skipped", 2, func(int) string { return item(1) + `,{"item": null}` }, false},
		{"cut off at the cap", 501, func(offset int) string {
			parts := make([]string, 50)
			for i := range parts {
				parts[i] = item(offset + i)
			}
			return strings.Join(parts, ",")
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := newFakeSpotify(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/playlists/"+id {
					answer(
						http.StatusOK,
						fmt.Sprintf(`{"name": "Mix", "description": "Road songs", "snapshot_id": "snap-1",
						"public": true, "collaborative": true, "owner": {"id": "user-1"}, "items": {"total": %d}}`, tc.total),
					)(
						w,
						r,
					)
					return
				}
				offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
				next := "null"
				if tc.total > offset+50 {
					next = `"more"`
				}
				answer(
					http.StatusOK,
					fmt.Sprintf(`{"items": [%s], "next": %s, "total": %d}`, tc.items(offset), next, tc.total),
				)(
					w,
					r,
				)
			})
			s, _, _ := newConnectedService(t, validToken(), api)
			got, err := mustAPI(t, s).Playlist(context.Background(), id)
			if err != nil {
				t.Fatal(err)
			}
			if got.SnapshotID != "snap-1" || got.Description != "Road songs" || !got.Public || !got.Collaborative ||
				got.Complete != tc.complete {
				t.Errorf(
					"playlist %q %q public %v collaborative %v complete %v; want snap-1, Road songs, true, true, %v",
					got.SnapshotID,
					got.Description,
					got.Public,
					got.Collaborative,
					got.Complete,
					tc.complete,
				)
			}
		})
	}

	// A playlist whose items Spotify refuses is not complete, whatever its total.
	api := newFakeSpotify(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/playlists/"+id {
			answer(http.StatusOK, `{"name": "Theirs", "owner": {"id": "other"}, "items": {"total": 0}}`)(w, r)
			return
		}
		answer(http.StatusForbidden, "")(w, r)
	})
	s, _, _ := newConnectedService(t, validToken(), api)
	if got, err := mustAPI(t, s).Playlist(context.Background(), id); err != nil || got.Complete {
		t.Errorf("a refused playlist: %+v, %v; want not complete", got, err)
	}
}

func TestShowListsEpisodesNewestFirstWithTheShowsName(t *testing.T) {
	const id = "0000000000000000000006"
	// episodes are 60 of them, Spotify sending the oldest first over two pages; every one has the
	// release date of its day, and two share a day.
	episode := func(n int) string {
		date := fmt.Sprintf("2026-01-%02d", n%28+1)
		if n >= 56 {
			date = "2026-02-01"
		}
		return fmt.Sprintf(
			`{"uri": "spotify:episode:%022d", "name": "Episode %d", "duration_ms": 1000, "release_date": %q,
			"images": [{"url": "https://i.scdn.co/image/ep"}]}`,
			n,
			n,
			date,
		)
	}
	episodes := func(from, n int) string {
		items := make([]string, n)
		for i := range items {
			items[i] = episode(from + i)
		}
		return strings.Join(items, ",")
	}
	api := newFakeSpotify(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/shows/" + id:
			answer(
				http.StatusOK,
				`{"name": "Cast", "publisher": "Gone", "external_urls": {"spotify": "https://open.spotify.com/show/`+id+`"},
				"images": [{"url": "https://i.scdn.co/image/big"}]}`,
			)(
				w,
				r,
			)
		case "/v1/shows/" + id + "/episodes":
			offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
			if offset == 0 {
				answer(http.StatusOK, pageJSON(episodes(0, 50), 0, 50, 60))(w, r)
				return
			}
			answer(http.StatusOK, pageJSON("null,"+episodes(50, 10), 50, 11, 60))(w, r)
		default:
			answer(http.StatusNotFound, "")(w, r)
		}
	})
	s, _, _ := newConnectedService(t, validToken(), api)
	got, err := mustAPI(t, s).Show(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if got.URI != "spotify:show:"+id || got.Type != "show" || got.Name != "Cast" || got.Owner != "" ||
		got.CoverURL != "https://i.scdn.co/image/big" || got.URL != "https://open.spotify.com/show/"+id ||
		got.Total != 60 || got.Unavailable != "" {
		t.Errorf("header %+v", got)
	}
	if len(got.Tracks) != 60 {
		t.Fatalf("%d episodes, want 60", len(got.Tracks))
	}
	for i, tr := range got.Tracks {
		if tr.Album != "Cast" || len(tr.Artists) != 1 || tr.Artists[0] != "Cast" || tr.AlbumURI != "" {
			t.Errorf("episode %d: %+v, want the show's name as album and artist", i, tr)
		}
	}
	// The four of 2026-02-01 come first in the order Spotify sent them, then the days downward.
	first := make([]string, 0, len(got.Tracks[:4]))
	for _, tr := range got.Tracks[:4] {
		first = append(first, tr.URI)
	}
	if want := []string{epURI(56), epURI(57), epURI(58), epURI(59)}; !reflect.DeepEqual(first, want) {
		t.Errorf("first episodes %v, want %v", first, want)
	}
	if got.Tracks[4].URI != epURI(27) || got.Tracks[len(got.Tracks)-1].URI != epURI(28) {
		t.Errorf(
			"then %s ... %s; want %s ... %s",
			got.Tracks[4].URI,
			got.Tracks[len(got.Tracks)-1].URI,
			epURI(27),
			epURI(28),
		)
	}
	reqs := api.seen()
	if len(reqs) != 3 || !strings.Contains(reqs[1].query, "market=from_token") ||
		!strings.Contains(reqs[2].query, "offset=50") {
		t.Errorf("requests %+v, want the show and two pages of episodes for the market", reqs)
	}
}

func epURI(n int) string { return fmt.Sprintf("spotify:episode:%022d", n) }

func TestShowRefusedEpisodesAreRestricted(t *testing.T) {
	api := newFakeSpotify(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/episodes") {
			answer(http.StatusForbidden, `{"error":{"status":403,"message":"Forbidden"}}`)(w, r)
			return
		}
		answer(http.StatusOK, `{"name": "Cast"}`)(w, r)
	})
	s, _, _ := newConnectedService(t, validToken(), api)
	got, err := mustAPI(t, s).Show(context.Background(), "0000000000000000000006")
	if err != nil || got.Name != "Cast" || got.Tracks != nil || got.Unavailable != UnavailableRestricted {
		t.Errorf("a refused list: %+v, %v; want the header and restricted", got, err)
	}
}

func TestContextTracksStopAt500(t *testing.T) {
	api := newFakeSpotify(t, func(w http.ResponseWriter, r *http.Request) {
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		items := make([]string, 50)
		for i := range items {
			items[i] = fmt.Sprintf(`{"track": {"uri": "spotify:track:%022d", "name": "T"}}`, offset+i)
		}
		answer(http.StatusOK, pageJSON(strings.Join(items, ","), offset, 50, 1200))(w, r)
	})
	s, _, _ := newConnectedService(t, validToken(), api)
	got, err := mustAPI(t, s).SavedTracks(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Tracks) != maxContextTracks || got.Total != 1200 || got.Name != "Liked Songs" ||
		got.Type != "collection" {
		t.Errorf(
			"%d tracks of %d, %q %q; want %d of 1200 Liked Songs",
			len(got.Tracks),
			got.Total,
			got.Name,
			got.Type,
			maxContextTracks,
		)
	}
	if n := len(api.seen()); n != maxContextTracks/pageSize {
		t.Errorf("%d requests, want %d", n, maxContextTracks/pageSize)
	}
	if r := api.seen()[0]; r.path != "/v1/me/tracks" || !strings.Contains(r.query, "market=from_token") {
		t.Errorf("request %+v, want GET /v1/me/tracks", r)
	}
}

func TestRefusedListIsRestricted(t *testing.T) {
	for _, refusal := range []http.HandlerFunc{
		answer(http.StatusForbidden, `{"error":{"status":403,"message":"Forbidden"}}`),
		answer(http.StatusNotFound, `{"error":{"status":404,"message":"Not found."}}`),
	} {
		api := newFakeSpotify(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v1/playlists/0000000000000000000002" {
				answer(http.StatusOK, `{"name": "Theirs", "owner": {"id": "other", "display_name": "Other"}}`)(w, r)
				return
			}
			refusal(w, r)
		})
		s, _, _ := newConnectedService(t, validToken(), api)
		a := mustAPI(t, s)
		pl, err := a.Playlist(context.Background(), "0000000000000000000002")
		if err != nil || pl.Tracks != nil || pl.Unavailable != UnavailableRestricted || pl.Name != "Theirs" ||
			pl.Owner != "Other" {
			t.Errorf("playlist %+v, %v; want its header and restricted tracks", pl, err)
		}
		liked, err := a.SavedTracks(context.Background())
		if err != nil || liked.Tracks != nil || liked.Unavailable != UnavailableRestricted {
			t.Errorf("Liked Songs %+v, %v; want restricted tracks", liked, err)
		}
	}

	// A refused album is an error, not a missing list.
	api := newFakeSpotify(t, answer(http.StatusNotFound, ""))
	s, _, _ := newConnectedService(t, validToken(), api)
	if _, err := mustAPI(t, s).Album(context.Background(), "0000000000000000000001"); err == nil {
		t.Error("missing album: no error")
	}
}

func TestArtistIsHeaderOnly(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusOK, `{"name": "Band",
		"external_urls": {"spotify": "https://open.spotify.com/artist/0000000000000000000005"},
		"images": [{"url": "https://i.scdn.co/image/band"}]}`))
	s, _, _ := newConnectedService(t, validToken(), api)
	got, err := mustAPI(t, s).Artist(context.Background(), "0000000000000000000005")
	if err != nil {
		t.Fatal(err)
	}
	want := &PlayingContext{
		URI:         "spotify:artist:0000000000000000000005",
		Type:        "artist",
		Name:        "Band",
		CoverURL:    "https://i.scdn.co/image/band",
		URL:         "https://open.spotify.com/artist/0000000000000000000005",
		Unavailable: UnavailableRestricted,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("artist %+v\nwant %+v", got, want)
	}
	if n := len(api.seen()); n != 1 {
		t.Errorf("%d requests, want 1", n)
	}
}

func TestSearchAsksForTenOfEachTypeAndMapsThem(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusOK, `{
		"tracks": {"total": 25, "items": [null, `+trackJSON(1, 1)+`]},
		"albums": {"total": 2, "items": [null, {"uri": "spotify:album:0000000000000000000001", "name": "Album",
			"album_type": "single", "release_date": "1999-05", "images": [{"url": "https://i.scdn.co/image/big"}],
			"external_urls": {"spotify": "https://open.spotify.com/album/0000000000000000000001"},
			"artists": [{"name": "A"}, {"name": "B"}]}]},
		"artists": {"total": 1, "items": [{"uri": "spotify:artist:0000000000000000000002", "name": "Artist",
			"images": [{"url": "https://i.scdn.co/image/artist"}], "external_urls": {"spotify": "https://example.com/x"}}]}}`))
	s, _, _ := newConnectedService(t, validToken(), api)
	got, err := mustAPI(t, s).Search(context.Background(), "a b", []string{"track", "album", "artist"}, 10)
	if err != nil {
		t.Fatal(err)
	}
	req := api.seen()[len(api.seen())-1]
	q, _ := url.ParseQuery(req.query)
	if req.path != "/v1/search" || q.Get("q") != "a b" || q.Get("type") != "track,album,artist" ||
		q.Get("limit") != "10" || q.Get("offset") != "10" || q.Has("market") {
		t.Errorf("request %s?%s, want the search from 10 with no market", req.path, req.query)
	}
	if got.Tracks == nil || len(got.Tracks.Items) != 1 || got.Tracks.Total != 25 || !got.Tracks.HasMore ||
		got.Tracks.Next != 12 {
		t.Errorf("tracks %+v, want 1 item skipping the null, total 25, more and next 12", got.Tracks)
	}
	if got.Albums == nil || len(got.Albums.Items) != 1 || got.Albums.HasMore {
		t.Fatalf("albums %+v, want 1 item and no more", got.Albums)
	}
	if al := got.Albums.Items[0]; al.Name != "Album" || al.Year != "1999" || al.Type != "single" ||
		strings.Join(al.Artists, ",") != "A,B" || al.CoverURL != "https://i.scdn.co/image/big" ||
		al.URL != "https://open.spotify.com/album/0000000000000000000001" {
		t.Errorf("album %+v", al)
	}
	if got.Artists == nil || len(got.Artists.Items) != 1 {
		t.Fatalf("artists %+v, want 1", got.Artists)
	}
	if ar := got.Artists.Items[0]; ar.Name != "Artist" || ar.CoverURL != "https://i.scdn.co/image/artist" ||
		ar.URL != "" {
		t.Errorf("artist %+v, want its cover and no link outside open.spotify.com", ar)
	}
}

func TestSearchLeavesOutTypesNotAskedFor(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusOK, `{"albums": {"total": 0, "items": []}}`))
	s, _, _ := newConnectedService(t, validToken(), api)
	got, err := mustAPI(t, s).Search(context.Background(), "x", []string{"album"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got.Tracks != nil || got.Artists != nil || got.Albums == nil || got.Albums.Items == nil {
		t.Errorf("result %+v, want only an empty albums page", got)
	}
}

func TestSearchRateLimit(t *testing.T) {
	api := newFakeSpotify(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "3")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	s, _, _ := newConnectedService(t, validToken(), api)
	var rl *RateLimitError
	if _, err := mustAPI(
		t,
		s,
	).Search(context.Background(), "x", []string{"track"}, 0); !errors.As(err, &rl) ||
		rl.RetryAfter != 3*time.Second {
		t.Errorf("search: %v, want a RateLimitError of 3s", err)
	}
}

// A page shorter than asked for, with more after it, says where the next one starts, so a request
// for the next page skips nothing.
func TestSearchPageShorterThanAskedForSaysWhereTheNextStarts(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusOK, `{"tracks": {"total": 25, "items": [null, `+trackJSON(1, 2)+`]}}`))
	s, _, _ := newConnectedService(t, validToken(), api)
	got, err := mustAPI(t, s).Search(context.Background(), "x", []string{"track"}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Tracks.Items) != 2 || !got.Tracks.HasMore || got.Tracks.Next != 13 {
		t.Errorf("tracks %+v, want 2 items, more and next 13", got.Tracks)
	}
}

// A type Spotify left out of its answer is an empty page whose next offset is the one asked for.
func TestSearchMissingTypeStaysAtItsOffset(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusOK, `{}`))
	s, _, _ := newConnectedService(t, validToken(), api)
	got, err := mustAPI(t, s).Search(context.Background(), "x", []string{"album"}, 20)
	if err != nil {
		t.Fatal(err)
	}
	if got.Albums == nil || len(got.Albums.Items) != 0 || got.Albums.HasMore || got.Albums.Next != 20 {
		t.Errorf("albums %+v, want an empty page with no more at next 20", got.Albums)
	}
}

// Spotify takes offsets up to 1000, so a page whose next offset is past it has no more.
func TestSearchHasNoMoreBeyondTheOffsetCap(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusOK, `{"tracks": {"total": 5000, "items": [`+trackJSON(1, 10)+`]}}`))
	s, _, _ := newConnectedService(t, validToken(), api)
	for offset, want := range map[int]bool{990: true, 1000: false} {
		got, err := mustAPI(t, s).Search(context.Background(), "x", []string{"track"}, offset)
		if err != nil {
			t.Fatal(err)
		}
		if got.Tracks.HasMore != want {
			t.Errorf("offset %d: hasMore %v, want %v", offset, got.Tracks.HasMore, want)
		}
	}
}

func TestArtistAlbumsAsksForAlbumsAndSinglesWithNoMarketAndMapsThem(t *testing.T) {
	album := func(n int, date string) string {
		return fmt.Sprintf(`{"uri": "spotify:album:000000000000000000000%d", "name": "Album %d",
			"album_type": "album", "release_date": %q, "artists": [{"name": "A"}]}`, n, n, date)
	}
	api := newFakeSpotify(t, answer(http.StatusOK, `{"total": 25, "items": [null, `+
		album(1, "2020")+`,`+album(2, "2020-05")+`,`+album(3, "2020-05-01")+`,`+album(4, "")+`]}`))
	s, _, _ := newConnectedService(t, validToken(), api)
	got, err := mustAPI(t, s).ArtistAlbums(context.Background(), "0000000000000000000005", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	req := api.seen()[len(api.seen())-1]
	q, _ := url.ParseQuery(req.query)
	if req.path != "/v1/artists/0000000000000000000005/albums" || q.Get("include_groups") != "album,single" ||
		q.Get("limit") != "10" || q.Get("offset") != "10" || q.Has("market") {
		t.Errorf("request %s?%s, want albums and singles from 10 with no market", req.path, req.query)
	}
	if len(got.Items) != 4 || got.Total != 25 || !got.HasMore || got.Next != 15 {
		t.Fatalf("page %+v, want 4 items skipping the null, total 25, more and next 15", got)
	}
	for i, year := range []string{"2020", "2020", "2020", ""} {
		if got.Items[i].Year != year {
			t.Errorf("item %d year %q, want %q", i, got.Items[i].Year, year)
		}
	}
}

func TestArtistAlbumsRateLimit(t *testing.T) {
	api := newFakeSpotify(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "3")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	s, _, _ := newConnectedService(t, validToken(), api)
	var rl *RateLimitError
	if _, err := mustAPI(
		t,
		s,
	).ArtistAlbums(context.Background(), "0000000000000000000005", "single", 0); !errors.As(err, &rl) ||
		rl.RetryAfter != 3*time.Second {
		t.Errorf("artist albums: %v, want a RateLimitError of 3s", err)
	}
}

func TestTrackCarriesArtistAndAlbumURIs(t *testing.T) {
	api := newFakeSpotify(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/tracks/0000000000000000000001" {
			answer(http.StatusNotFound, "")(w, r)
			return
		}
		answer(http.StatusOK, `{"uri": "spotify:track:0000000000000000000001", "name": "Song", "duration_ms": 1000,
			"artists": [{"name": "Nameless"}, {"uri": "spotify:artist:0000000000000000000002", "name": "A"}],
			"album": {"uri": "spotify:album:0000000000000000000003", "name": "Album"}}`)(w, r)
	})
	s, _, _ := newConnectedService(t, validToken(), api)
	got, err := mustAPI(t, s).Track(context.Background(), "0000000000000000000001")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.ArtistURIs, []string{"", "spotify:artist:0000000000000000000002"}) ||
		got.AlbumURI != "spotify:album:0000000000000000000003" || got.Album != "Album" {
		t.Errorf("track %+v, want its artist URIs aligned with the names, and the album URI", got)
	}
}

func TestRecentlyPlayedDecodes(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusOK, `{"items": [
		{"track": {"uri": "spotify:track:0000000000000000000001", "name": "Song", "duration_ms": 1000,
			"external_urls": {"spotify": "https://open.spotify.com/track/0000000000000000000001"},
			"artists": [{"uri": "spotify:artist:0000000000000000000005", "name": "A"}],
			"album": {"uri": "spotify:album:0000000000000000000002", "name": "Album",
				"external_urls": {"spotify": "https://open.spotify.com/album/0000000000000000000002"},
				"images": [{"url": "https://i.scdn.co/image/big"}, {"url": "https://i.scdn.co/image/small"}],
				"artists": [{"uri": "spotify:artist:0000000000000000000006", "name": "Album Artist"}]}},
			"played_at": "2026-12-05T10:00:00.000Z",
			"context": {"type": "album", "uri": "spotify:album:0000000000000000000002"}},
		{"track": null, "played_at": "2026-12-05T09:59:00.000Z", "context": null},
		{"track": {"uri": "spotify:track:0000000000000000000003", "name": "Loose"},
			"played_at": "2026-12-05T09:58:00.000Z", "context": null}
	], "next": null}`))
	s, _, _ := newConnectedService(t, validToken(), api)
	got, full, err := mustAPI(t, s).RecentlyPlayed(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	want := []Played{
		{
			Track: Track{
				URI:        "spotify:track:0000000000000000000001",
				Name:       "Song",
				Artists:    []string{"A"},
				ArtistURIs: []string{"spotify:artist:0000000000000000000005"},
				Album:      "Album",
				AlbumURI:   "spotify:album:0000000000000000000002",
				CoverURL:   "https://i.scdn.co/image/big",
				DurationMS: 1000,
				URL:        "https://open.spotify.com/track/0000000000000000000001",
			},
			PlayedAt: "2026-12-05T10:00:00.000Z",
			Context:  &PlayerContext{URI: "spotify:album:0000000000000000000002", Type: "album"},
			album: &playedAlbum{
				uri: "spotify:album:0000000000000000000002", name: "Album", coverURL: "https://i.scdn.co/image/big",
				url:     "https://open.spotify.com/album/0000000000000000000002",
				artists: []playedArtist{{uri: "spotify:artist:0000000000000000000006", name: "Album Artist"}},
			},
			artists: []playedArtist{{uri: "spotify:artist:0000000000000000000005", name: "A"}},
		},
		{
			Track:    Track{URI: "spotify:track:0000000000000000000003", Name: "Loose"},
			PlayedAt: "2026-12-05T09:58:00.000Z",
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("recently played %+v\nwant %+v", got, want)
	}
	if full {
		t.Error("full for 3 plays, want not full")
	}
	if reqs := api.seen(); len(reqs) != 1 || reqs[0].path != "/v1/me/player/recently-played" ||
		reqs[0].query != "limit=50" {
		t.Errorf("requests %+v, want one GET /v1/me/player/recently-played?limit=50", reqs)
	}
}

func TestRecentlyPlayedSendsBefore(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusOK, `{"items": []}`))
	s, _, _ := newConnectedService(t, validToken(), api)
	if _, _, err := mustAPI(t, s).RecentlyPlayed(context.Background(), "1796464800000"); err != nil {
		t.Fatal(err)
	}
	if reqs := api.seen(); len(reqs) != 1 || reqs[0].query != "before=1796464800000&limit=50" {
		t.Errorf("requests %+v, want one with before and limit", reqs)
	}
}

func TestPlaylistHeaderAsksForItsFields(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusOK, `{"name": "Mix",
		"external_urls": {"spotify": "https://open.spotify.com/playlist/0000000000000000000002"},
		"images": [{"url": "https://i.scdn.co/image/mosaic"}]}`))
	s, _, _ := newConnectedService(t, validToken(), api)
	got, err := mustAPI(t, s).PlaylistHeader(context.Background(), "0000000000000000000002")
	want := PlaylistHeader{
		Name:     "Mix",
		CoverURL: "https://i.scdn.co/image/mosaic",
		URL:      "https://open.spotify.com/playlist/0000000000000000000002",
	}
	if err != nil || got != want {
		t.Errorf("header %+v, %v; want %+v", got, err, want)
	}
	if reqs := api.seen(); len(reqs) != 1 || reqs[0].path != "/v1/playlists/0000000000000000000002" ||
		reqs[0].query != "fields=name%2Cimages%2Cexternal_urls" {
		t.Errorf("requests %+v, want one header request", reqs)
	}
}

func TestPlaylistsMapsWhatTheListShows(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusOK, `{"total": 30, "items": [null,
		{"uri": "spotify:playlist:0000000000000000000001", "name": "Mine", "images": [{"url": "https://i.scdn.co/image/p"}],
		 "external_urls": {"spotify": "https://open.spotify.com/playlist/0000000000000000000001"},
		 "owner": {"id": "user-1", "display_name": "Me"}, "items": {"total": 12}, "tracks": {"total": 99}},
		{"uri": "spotify:playlist:0000000000000000000002", "name": "Mix", "owner": {"id": "spotify"}, "items": {"total": 50}},
		{"uri": "spotify:playlist:0000000000000000000003", "name": "Bare", "owner": {"id": "user-2", "display_name": "Other"}},
		{"uri": "spotify:playlist:0000000000000000000004", "name": "Shared", "collaborative": true, "owner": {"id": "user-2"}}]}`))
	s, _, _ := newConnectedService(t, validToken(), api)
	got, err := mustAPI(t, s).Playlists(context.Background(), "user-1", 20)
	if err != nil {
		t.Fatal(err)
	}
	req := api.seen()[0]
	if req.path != "/v1/me/playlists" || req.query != "limit=20&offset=20" {
		t.Errorf("request %s?%s, want 20 playlists from 20", req.path, req.query)
	}
	want := []PlaylistSummary{
		{
			URI:      "spotify:playlist:0000000000000000000001",
			Name:     "Mine",
			CoverURL: "https://i.scdn.co/image/p",
			Owner:    "Me",
			OwnerID:  "user-1",
			Writable: true,
			Total:    12,
			URL:      "https://open.spotify.com/playlist/0000000000000000000001",
		},
		{
			URI:          "spotify:playlist:0000000000000000000002",
			Name:         "Mix",
			Owner:        "spotify",
			OwnerID:      "spotify",
			SpotifyOwned: true,
			Total:        50,
		},
		{URI: "spotify:playlist:0000000000000000000003", Name: "Bare", Owner: "Other", OwnerID: "user-2"},
		{
			URI:           "spotify:playlist:0000000000000000000004",
			Name:          "Shared",
			Owner:         "user-2",
			OwnerID:       "user-2",
			Collaborative: true,
			Writable:      true,
		},
	}
	if !reflect.DeepEqual(got.Items, want) {
		t.Errorf("playlists %+v\nwant %+v", got.Items, want)
	}
	if got.Total != 30 || !got.HasMore || got.Next != 25 {
		t.Errorf("page total %d, more %v, next %d; want 30, true, 25", got.Total, got.HasMore, got.Next)
	}
}

func TestSavedAlbumsUnwrapsTheAlbumsAndSkipsNulls(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusOK, `{"total": 3, "items": [null,
		{"added_at": "2026-01-01T00:00:00Z", "album": {"uri": "spotify:album:0000000000000000000001", "name": "Saved",
		 "album_type": "album", "release_date": "2001-02-03", "artists": [{"uri": "spotify:artist:0000000000000000000002", "name": "A"}]}},
		{"added_at": "2026-01-01T00:00:00Z", "album": null}]}`))
	s, _, _ := newConnectedService(t, validToken(), api)
	got, err := mustAPI(t, s).SavedAlbums(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	req := api.seen()[0]
	if req.path != "/v1/me/albums" || req.query != "limit=20&offset=0" {
		t.Errorf("request %s?%s, want 20 albums from 0 and no market", req.path, req.query)
	}
	if len(got.Items) != 1 || got.Items[0].Name != "Saved" || got.Items[0].Year != "2001" ||
		strings.Join(got.Items[0].Artists, ",") != "A" {
		t.Errorf("albums %+v, want the one saved album", got.Items)
	}
	if got.Total != 3 || got.Next != 3 || got.HasMore {
		t.Errorf("page total %d, next %d, more %v; want 3, 3, false", got.Total, got.Next, got.HasMore)
	}
}

func TestTopArtistsAsksForTheLastSixMonths(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusOK, `{"total": 20, "items": [null,
		{"uri": "spotify:artist:0000000000000000000001", "name": "Artist", "images": [{"url": "https://i.scdn.co/image/a"}]}]}`))
	s, _, _ := newConnectedService(t, validToken(), api)
	got, err := mustAPI(t, s).TopArtists(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	req := api.seen()[0]
	if q, _ := url.ParseQuery(req.query); req.path != "/v1/me/top/artists" || q.Get("limit") != "20" ||
		q.Get("time_range") != "medium_term" {
		t.Errorf("request %s?%s, want 20 artists of medium_term", req.path, req.query)
	}
	if len(got.Items) != 1 || got.Items[0].Name != "Artist" || got.Items[0].CoverURL != "https://i.scdn.co/image/a" {
		t.Errorf("artists %+v, want the one artist", got.Items)
	}
}

func TestFollowedArtistsPassTheCursorOn(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusOK, `{"artists": {"total": 45, "items": [null,
		{"uri": "spotify:artist:0000000000000000000001", "name": "Artist", "images": [{"url": "https://i.scdn.co/image/a"}]}],
		"next": "https://api.spotify.com/v1/me/following?type=artist&limit=20&after=0000000000000000000001",
		"cursors": {"after": "0000000000000000000001"}}}`))
	s, _, _ := newConnectedService(t, validToken(), api)
	a := mustAPI(t, s)
	got, err := a.FollowedArtists(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	req := api.seen()[0]
	if q, _ := url.ParseQuery(req.query); req.path != "/v1/me/following" || q.Get("type") != "artist" ||
		q.Get("limit") != "20" || q.Has("after") {
		t.Errorf("first request %s?%s, want 20 artists and no cursor", req.path, req.query)
	}
	if len(got.Items) != 1 || got.Items[0].Name != "Artist" || got.Items[0].CoverURL != "https://i.scdn.co/image/a" {
		t.Errorf("artists %+v, want the one artist", got.Items)
	}
	if got.Total != 45 || !got.HasMore || got.NextCursor != "0000000000000000000001" {
		t.Errorf(
			"page total %d, more %v, cursor %q; want 45, true, the last id",
			got.Total,
			got.HasMore,
			got.NextCursor,
		)
	}
	if _, err := a.FollowedArtists(context.Background(), "0000000000000000000001"); err != nil {
		t.Fatal(err)
	}
	if q, _ := url.ParseQuery(api.seen()[1].query); q.Get("after") != "0000000000000000000001" {
		t.Errorf("second request %s, want the cursor passed on", api.seen()[1].query)
	}
}

// Spotify still sends cursors.after on the last page; only a null next ends the list.
func TestFollowedArtistsLastPageHasNoCursor(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusOK, `{"artists": {"total": 1, "items": [
		{"uri": "spotify:artist:0000000000000000000001", "name": "Artist"}],
		"next": null, "cursors": {"after": "0000000000000000000001"}}}`))
	s, _, _ := newConnectedService(t, validToken(), api)
	got, err := mustAPI(t, s).FollowedArtists(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Items) != 1 || got.HasMore || got.NextCursor != "" {
		t.Errorf("page %+v, want one artist, no more and no cursor", got)
	}
}

func TestHomeListsRateLimit(t *testing.T) {
	api := newFakeSpotify(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "3")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	s, _, _ := newConnectedService(t, validToken(), api)
	a := mustAPI(t, s)
	var rl *RateLimitError
	if _, err := a.Playlists(context.Background(), "", 0); !errors.As(err, &rl) || rl.RetryAfter != 3*time.Second {
		t.Errorf("playlists: %v, want a RateLimitError of 3s", err)
	}
	if _, err := a.SavedAlbums(context.Background(), 0); !errors.As(err, &rl) {
		t.Errorf("saved albums: %v, want a RateLimitError", err)
	}
	if _, err := a.TopArtists(context.Background()); !errors.As(err, &rl) {
		t.Errorf("top artists: %v, want a RateLimitError", err)
	}
	if _, err := a.FollowedArtists(context.Background(), ""); !errors.As(err, &rl) {
		t.Errorf("followed artists: %v, want a RateLimitError", err)
	}
}

func TestPlaylistDescription(t *testing.T) {
	text, null, empty := "Road songs", "null", ""
	for _, tc := range []struct {
		name string
		in   *string
		want string
	}{
		{"text", &text, "Road songs"},
		{"absent", nil, ""},
		{"empty", &empty, ""},
		{"the text null that Spotify sends for no description", &null, ""},
	} {
		if got := playlistDescription(tc.in); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestWidest(t *testing.T) {
	tests := []struct {
		name   string
		images []apiImage
		want   string
	}{
		{"none", nil, ""},
		{"widest first", []apiImage{{"big", 640}, {"mid", 300}, {"small", 64}}, "big"},
		{"widest last", []apiImage{{"small", 64}, {"mid", 300}, {"big", 640}}, "big"},
		{"no widths keeps the first", []apiImage{{"a", 0}, {"b", 0}}, "a"},
		{"skips an empty url", []apiImage{{"", 640}, {"b", 300}}, "b"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := widest(tt.images); got != tt.want {
				t.Errorf("widest = %q, want %q", got, tt.want)
			}
		})
	}
}
