package spotify

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

const (
	privateSignInPath  = "/desktop/spotify/private/signin"
	privateAccountPath = "/desktop/spotify/private/account"
)

// privateToken is a saved token of the private API, unlike validToken's.
func privateToken(expiry time.Time) *oauth2.Token {
	return &oauth2.Token{
		AccessToken: "private-access-0", TokenType: "Bearer", RefreshToken: "private-refresh-0", Expiry: expiry,
	}
}

// fakeDevice is Spotify's device code sign-in: its token endpoint answers each poll with the next
// of polls, the last one again and again. An empty poll approves, any other is an error code.
type fakeDevice struct {
	srv  *httptest.Server
	code map[string]any

	mu      sync.Mutex
	polls   []string
	devices []url.Values
	tokens  []url.Values
}

func newFakeDevice(t *testing.T, s *Service, polls ...string) *fakeDevice {
	t.Helper()
	f := &fakeDevice{polls: polls, code: map[string]any{
		"device_code": "device-code", "user_code": "ABC123", "interval": 1, "expires_in": 300,
		"verification_uri":          "https://spotify.test/pair",
		"verification_uri_complete": "https://spotify.test/pair?code=ABC123",
	}}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/device" {
			f.devices = append(f.devices, r.PostForm)
			_ = json.NewEncoder(w).Encode(f.code)
			return
		}
		f.tokens = append(f.tokens, r.PostForm)
		poll := f.polls[0]
		if len(f.polls) > 1 {
			f.polls = f.polls[1:]
		}
		if poll != "" {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": poll})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "private-access-1", "refresh_token": "private-refresh-1",
			"token_type": "Bearer", "expires_in": 3600,
		})
	}))
	t.Cleanup(f.srv.Close)
	s.mu.Lock()
	s.endpoint = oauth2.Endpoint{
		DeviceAuthURL: f.srv.URL + "/device",
		TokenURL:      f.srv.URL + "/api/token",
		AuthStyle:     oauth2.AuthStyleInParams,
	}
	s.mu.Unlock()
	return f
}

func (f *fakeDevice) tokenForms() []url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.tokens)
}

func startPrivateSignIn(t *testing.T, s *Service) privateSignInView {
	t.Helper()
	r := call(t, s, http.MethodPost, privateSignInPath, "{}")
	if r.status != http.StatusOK {
		t.Fatalf("sign in: status %d: %s", r.status, r.body)
	}
	var v privateSignInView
	decode(t, r, &v)
	return v
}

func privateStatus(t *testing.T, s *Service) string {
	t.Helper()
	var v privateStatusView
	decode(t, call(t, s, http.MethodGet, privateSignInPath, ""), &v)
	return v.Status
}

// endedStatus waits for the sign-in to stop pending.
func endedStatus(t *testing.T, s *Service) string {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if st := privateStatus(t, s); st != signInPending {
			return st
		}
	}
	t.Fatal("the sign-in is still pending")
	return ""
}

func TestPrivateSignInIsApproved(t *testing.T) {
	t.Parallel()
	saved := secretSettings()
	s, path := newService(t, saved)
	f := newFakeDevice(t, s, "authorization_pending", "")
	if st := privateStatus(t, s); st != "" {
		t.Errorf("status %q before a sign-in, want none", st)
	}
	v := startPrivateSignIn(t, s)
	if v.UserCode != "ABC123" || v.VerificationURI != "https://spotify.test/pair" ||
		v.VerificationURIComplete != "https://spotify.test/pair?code=ABC123" {
		t.Errorf("answered %+v, want the code and its addresses", v)
	}
	if left := time.Until(v.ExpiresAt); left < 4*time.Minute || left > 5*time.Minute {
		t.Errorf("expires in %s, want 5 minutes", left)
	}
	if st := privateStatus(t, s); st != signInPending {
		t.Errorf("status %q, want pending", st)
	}
	if st := endedStatus(t, s); st != signInApproved {
		t.Fatalf("status %q, want approved", st)
	}

	f.mu.Lock()
	device := f.devices[0]
	f.mu.Unlock()
	if device.Get("client_id") != desktopClientID || device.Get("scope") != strings.Join(privateScopes, " ") {
		t.Errorf("asked for a code with %v, want the desktop app's client ID and the scopes", device)
	}
	polls := f.tokenForms()
	if len(polls) != 2 || polls[1].Get("device_code") != "device-code" ||
		polls[1].Get("client_id") != desktopClientID || polls[1].Has("client_secret") {
		t.Errorf("polled with %v, want the device code twice and no secret", polls)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "private-") || strings.Contains(string(raw), "privateToken") {
		t.Errorf("the file has the token in plain text:\n%s", raw)
	}
	got := load(t, path)
	if tok := got.PrivateToken; tok == nil || tok.AccessToken != "private-access-1" ||
		tok.RefreshToken != "private-refresh-1" {
		t.Errorf("saved token %+v, want the approved one", tok)
	}
	if got.Soloist.APIKey != saved.Soloist.APIKey || got.Account.Token == nil ||
		got.Account.Token.AccessToken != saved.Account.Token.AccessToken {
		t.Errorf("saved %+v, want the other secrets kept", got)
	}
}

func TestPrivateSignInEndsWithoutAToken(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, poll string
		expiresIn  int
		want       string
	}{
		{"denied", "access_denied", 300, signInDenied},
		{"expired at Spotify", "expired_token", 300, signInExpired},
		{"expired by the clock", "authorization_pending", 1, signInExpired},
		{"another error", "invalid_client", 300, signInFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s, path := newService(t, Settings{})
			f := newFakeDevice(t, s, tc.poll)
			f.code["expires_in"] = tc.expiresIn
			startPrivateSignIn(t, s)
			if st := endedStatus(t, s); st != tc.want {
				t.Errorf("status %q, want %q", st, tc.want)
			}
			if load(t, path).PrivateToken != nil {
				t.Error("a token was saved")
			}
		})
	}
}

// A saved token stays while a new sign-in runs, and doesn't hide how that one ended.
func TestPrivateSignInEndsBesideASavedToken(t *testing.T) {
	t.Parallel()
	saved := secretSettings()
	saved.PrivateToken = privateToken(time.Now())
	s, path := newService(t, saved)
	newFakeDevice(t, s, "access_denied")
	check := func(want string) {
		t.Helper()
		r := call(t, s, http.MethodGet, privateSignInPath, "")
		if got := strings.TrimSpace(r.body); got != want {
			t.Errorf("status answers %s, want %s", got, want)
		}
	}
	check(`{"status":"approved","signedIn":true}`)
	startPrivateSignIn(t, s)
	check(`{"status":"pending","signedIn":true}`)
	endedStatus(t, s)
	check(`{"status":"denied","signedIn":true}`)
	if tok := load(t, path).PrivateToken; tok == nil || tok.AccessToken != "private-access-0" {
		t.Errorf("saved token %+v, want the earlier one kept", tok)
	}
	call(t, s, http.MethodDelete, privateAccountPath, "{}")
	check(`{"status":"","signedIn":false}`)
}

func TestPrivateSignInThatCannotBeSavedFails(t *testing.T) {
	t.Parallel()
	s, _ := newService(t, Settings{})
	s.opts.SecretsKey = nil
	newFakeDevice(t, s, "")
	startPrivateSignIn(t, s)
	if st := endedStatus(t, s); st != signInFailed {
		t.Errorf("status %q, want failed", st)
	}
}

func TestPrivateSignInWithoutACode(t *testing.T) {
	s, _ := newService(t, Settings{})
	f := newFakeDevice(t, s, "")
	delete(f.code, "user_code")
	if r := call(t, s, http.MethodPost, privateSignInPath, "{}"); r.status != http.StatusBadGateway {
		t.Errorf("no code: status %d, want 502", r.status)
	}
	f.srv.Close()
	if r := call(t, s, http.MethodPost, privateSignInPath, "{}"); r.status != http.StatusBadGateway {
		t.Errorf("no answer: status %d, want 502", r.status)
	}
	if st := privateStatus(t, s); st != "" {
		t.Errorf("status %q, want none", st)
	}
}

// A code approved after the sign-out, or after a newer code, must not sign in.
func TestDroppedPrivateSignInSavesNothing(t *testing.T) {
	s, path := newService(t, Settings{})
	newFakeDevice(t, s, "authorization_pending")
	startPrivateSignIn(t, s)
	s.mu.Lock()
	first := s.privateSignIn
	s.mu.Unlock()
	startPrivateSignIn(t, s)
	s.endPrivateSignIn(first, time.Now().Add(time.Hour), privateToken(time.Time{}), nil)
	if st := privateStatus(t, s); st != signInPending {
		t.Errorf("status %q after the replaced sign-in ended, want the newer one pending", st)
	}

	s.mu.Lock()
	second := s.privateSignIn
	s.mu.Unlock()
	if r := call(t, s, http.MethodDelete, privateAccountPath, "{}"); r.status != http.StatusNoContent {
		t.Fatalf("sign out: status %d: %s", r.status, r.body)
	}
	s.endPrivateSignIn(second, time.Now().Add(time.Hour), privateToken(time.Time{}), nil)
	if st := privateStatus(t, s); st != "" {
		t.Errorf("status %q after the sign-out, want none", st)
	}
	if load(t, path).PrivateToken != nil {
		t.Error("a dropped sign-in saved its token")
	}
}

func TestEachSignInHasItsOwnSignOut(t *testing.T) {
	both := secretSettings()
	both.PrivateToken = privateToken(time.Now().Add(time.Hour))

	s, path := newService(t, both)
	s.mu.Lock()
	ts, err := s.privateTokenSourceLocked()
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if st := privateStatus(t, s); st != signInApproved {
		t.Errorf("status %q with a saved token, want approved", st)
	}
	call(t, s, http.MethodDelete, privateAccountPath, "{}")
	if got := load(t, path); got.PrivateToken != nil || got.Account.Token == nil || got.Soloist.APIKey == "" {
		t.Errorf("after the private sign-out: %+v, want only its token gone", got)
	}
	if st := privateStatus(t, s); st != "" {
		t.Errorf("status %q after the sign-out, want none", st)
	}
	if _, err := ts.Token(); !errors.Is(err, ErrDisconnected) {
		t.Errorf("earlier token source: %v, want ErrDisconnected", err)
	}

	s, path = newService(t, both)
	call(t, s, http.MethodDelete, "/desktop/spotify/account", "{}")
	call(t, s, http.MethodPut, "/desktop/spotify/settings", `{"account":{"clientId":"<other-id>"}}`)
	if got := load(t, path); got.PrivateToken == nil || got.Account.Token != nil {
		t.Errorf("after the account's disconnect: %+v, want the private token kept", got)
	}
}

func TestPrivateSignOutKeepsUnopenedSecrets(t *testing.T) {
	path := filepath.Join(t.TempDir(), SettingsFile)
	saved := secretSettings()
	saved.PrivateToken = privateToken(time.Now())
	if err := saved.Save(path, testSecretsKey); err != nil {
		t.Fatal(err)
	}
	s, err := New(t.Context(), Options{SettingsPath: path, DefaultDeviceName: testDeviceName})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Stop)
	call(t, s, http.MethodDelete, privateAccountPath, "{}")
	if got := load(t, path); got.PrivateToken == nil || got.Soloist.APIKey == "" {
		t.Errorf("after a sign-out while not signed in: %+v, want the sealed secrets kept", got)
	}
}

func TestPrivateTokenIsRefreshedAndSaved(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusOK, `{}`))
	s := newPrivateService(t, true, api)
	f := newFakeDevice(t, s, "")
	s.mu.Lock()
	s.settings.PrivateToken = privateToken(time.Now().Add(-time.Minute))
	s.mu.Unlock()
	now := setPrivateClock(s)
	getMadeForYou(t, s)
	*now = now.Add(privateAnswerTTL)
	getMadeForYou(t, s)
	forms := f.tokenForms()
	if len(forms) != 1 || forms[0].Get("refresh_token") != "private-refresh-0" ||
		forms[0].Get("client_id") != desktopClientID {
		t.Errorf("refreshed with %v, want once, as the desktop app", forms)
	}
	calls := privateCalls(api)
	if len(calls) != 2 || calls[1].auth != "Bearer private-access-1" {
		t.Errorf("private calls %+v, want two with the new token", calls)
	}
	got := load(t, s.opts.SettingsPath)
	if got.PrivateToken == nil || got.PrivateToken.RefreshToken != "private-refresh-1" ||
		got.Account.Token == nil || got.Account.Token.AccessToken != "access-0" {
		t.Errorf("saved %+v, want the new private token beside the account's", got)
	}
}
