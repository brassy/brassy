package spotify

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/tallica/music-server/desktop/internal/soloist"
)

const (
	testClientID = "test-client-id"
	testPort     = 47811
)

// fakeAccounts is Spotify's token endpoint: it records each request's form and answers with the
// next reply.
type fakeAccounts struct {
	srv *httptest.Server

	mu    sync.Mutex
	forms []url.Values
	reply map[string]any
	fail  bool
}

func newFakeAccounts(t *testing.T) *fakeAccounts {
	t.Helper()
	f := &fakeAccounts{reply: map[string]any{
		"access_token": "access-1", "token_type": "Bearer", "expires_in": 3600, "refresh_token": "refresh-1",
		"scope": strings.Join(scopes, " ") + " user-read-email",
	}}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/token" || r.ParseForm() != nil {
			http.NotFound(w, r)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		f.forms = append(f.forms, r.PostForm)
		w.Header().Set("Content-Type", "application/json")
		if f.fail {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(f.reply)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeAccounts) requests() []url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]url.Values(nil), f.forms...)
}

// newAccountService starts a service with saved account settings, signing in against f. Its clock
// is now, which the test may move.
func newAccountService(t *testing.T, f *fakeAccounts, account AccountSettings) (*Service, string, *time.Time) {
	t.Helper()
	path := filepath.Join(t.TempDir(), SettingsFile)
	if err := (Settings{Soloist: SoloistSettings{Mode: soloist.ModeOff}, Account: account}).Save(path, testSecretsKey); err != nil {
		t.Fatal(err)
	}
	s, err := New(context.Background(), Options{SettingsPath: path, DefaultDeviceName: testDeviceName, Port: testPort, SecretsKey: testSecretsKey})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Stop)
	s.endpoint = oauth2.Endpoint{
		AuthURL:   f.srv.URL + "/authorize",
		TokenURL:  f.srv.URL + "/api/token",
		AuthStyle: oauth2.AuthStyleInParams,
	}
	// The fake has no Web API, so a test that polls never reaches Spotify.
	s.mu.Lock()
	s.apiBase = f.srv.URL + "/v1"
	s.mu.Unlock()
	now := time.Now()
	s.signIns.now = func() time.Time { return now }
	return s, path, &now
}

// authorize starts a sign-in and returns the consent page's query.
func authorize(t *testing.T, s *Service) url.Values {
	t.Helper()
	r := callAs(t, s, http.MethodPost, "/desktop/spotify/authorize", "{}", "application/json")
	if r.status != http.StatusOK {
		t.Fatalf("authorize: status %d: %s", r.status, r.body)
	}
	var v authorizeView
	decode(t, r, &v)
	u, err := url.Parse(v.URL)
	if err != nil {
		t.Fatal(err)
	}
	return u.Query()
}

// callback is Spotify sending the browser back, and returns where the app redirects it.
func callback(t *testing.T, s *Service, q url.Values) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, callbackPath+"?"+q.Encode(), nil)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusFound {
		t.Fatalf("callback: status %d, want 302", rec.Code)
	}
	return rec.Header().Get("Location")
}

const settingsURL = "http://localhost:47811/settings#spotify"

func errorURL(code string) string {
	return "http://localhost:47811/settings?spotify_error=" + code + "#spotify"
}

func TestSignInSendsChallengeAndVerifier(t *testing.T) {
	f := newFakeAccounts(t)
	s, path, _ := newAccountService(t, f, AccountSettings{ClientID: testClientID})
	q := authorize(t, s)
	redirect := "http://127.0.0.1:47811/desktop/spotify/callback"
	for k, want := range map[string]string{
		"client_id":             testClientID,
		"response_type":         "code",
		"redirect_uri":          redirect,
		"code_challenge_method": "S256",
		"scope":                 "user-read-playback-state user-modify-playback-state user-read-currently-playing playlist-read-private playlist-read-collaborative user-library-read user-read-recently-played user-top-read",
	} {
		if got := q.Get(k); got != want {
			t.Errorf("authorize %s = %q, want %q", k, got, want)
		}
	}
	if q.Get("state") == "" || q.Get("code_challenge") == "" {
		t.Fatalf("authorize without state or challenge: %v", q)
	}

	if got := callback(t, s, url.Values{"code": {"the-code"}, "state": {q.Get("state")}}); got != settingsURL {
		t.Errorf("redirect %q, want %q", got, settingsURL)
	}
	reqs := f.requests()
	if len(reqs) != 1 {
		t.Fatalf("%d token requests, want 1", len(reqs))
	}
	form := reqs[0]
	for k, want := range map[string]string{
		"grant_type":   "authorization_code",
		"code":         "the-code",
		"client_id":    testClientID,
		"redirect_uri": redirect,
	} {
		if got := form.Get(k); got != want {
			t.Errorf("exchange %s = %q, want %q", k, got, want)
		}
	}
	if form.Has("client_secret") {
		t.Error("exchange sent a client secret")
	}
	sum := sha256.Sum256([]byte(form.Get("code_verifier")))
	if got := base64.RawURLEncoding.EncodeToString(sum[:]); got != q.Get("code_challenge") {
		t.Errorf("verifier %q doesn't match the challenge %q", form.Get("code_verifier"), q.Get("code_challenge"))
	}
	saved := load(t, path).Account
	if want := strings.Join(scopes, " ") + " user-read-email"; saved.Scopes != want {
		t.Errorf("saved scopes %q, want %q", saved.Scopes, want)
	}
	tok := saved.Token
	if tok == nil || tok.AccessToken != "access-1" || tok.RefreshToken != "refresh-1" {
		t.Errorf("saved token %+v, want access-1 and refresh-1", tok)
	}
	var st stateView
	decode(t, call(t, s, http.MethodGet, "/desktop/spotify/state", ""), &st)
	want := accountState{Configured: true, Connected: true, RedirectURI: redirect}
	if st.Account != want {
		t.Errorf("state account %+v, want %+v", st.Account, want)
	}
}

func TestSignInWithoutAGrantInTheReplyKeepsTheRequestedScopes(t *testing.T) {
	f := newFakeAccounts(t)
	f.reply = map[string]any{"access_token": "access-1", "token_type": "Bearer", "expires_in": 3600, "refresh_token": "refresh-1"}
	s, path, _ := newAccountService(t, f, AccountSettings{ClientID: testClientID})
	q := authorize(t, s)
	callback(t, s, url.Values{"code": {"the-code"}, "state": {q.Get("state")}})
	if got, want := load(t, path).Account.Scopes, strings.Join(scopes, " "); got != want {
		t.Errorf("saved scopes %q, want %q", got, want)
	}
	var st stateView
	decode(t, call(t, s, http.MethodGet, "/desktop/spotify/state", ""), &st)
	if st.Account.Reconnect {
		t.Error("a fully granted sign-in asks to reconnect")
	}
}

func TestSignInWithAnEmptyGrantAsksToReconnect(t *testing.T) {
	f := newFakeAccounts(t)
	f.reply["scope"] = ""
	s, path, _ := newAccountService(t, f, AccountSettings{ClientID: testClientID})
	q := authorize(t, s)
	callback(t, s, url.Values{"code": {"the-code"}, "state": {q.Get("state")}})
	if got := load(t, path).Account.Scopes; got != "" {
		t.Errorf("saved scopes %q, want none", got)
	}
	var st stateView
	decode(t, call(t, s, http.MethodGet, "/desktop/spotify/state", ""), &st)
	if !st.Account.Reconnect {
		t.Error("an empty grant doesn't ask to reconnect")
	}
}

func TestRedirectURIUsesTheProxyPort(t *testing.T) {
	s, _ := newService(t, Settings{})
	s.opts.Port = 51000
	var st stateView
	decode(t, call(t, s, http.MethodGet, "/desktop/spotify/state", ""), &st)
	if want := "http://127.0.0.1:51000/desktop/spotify/callback"; st.Account.RedirectURI != want {
		t.Errorf("redirect URI %q, want %q", st.Account.RedirectURI, want)
	}
}

func TestStateIsSingleUse(t *testing.T) {
	f := newFakeAccounts(t)
	s, _, _ := newAccountService(t, f, AccountSettings{ClientID: testClientID})
	state := authorize(t, s).Get("state")
	q := url.Values{"code": {"the-code"}, "state": {state}}
	if got := callback(t, s, q); got != settingsURL {
		t.Fatalf("first callback: %q", got)
	}
	if got := callback(t, s, q); got != errorURL("expired") {
		t.Errorf("second callback: %q, want %q", got, errorURL("expired"))
	}
	if got := callback(t, s, url.Values{"code": {"the-code"}, "state": {"made-up"}}); got != errorURL("expired") {
		t.Errorf("unknown state: %q, want %q", got, errorURL("expired"))
	}
	if n := len(f.requests()); n != 1 {
		t.Errorf("%d token requests, want 1", n)
	}
}

func TestStateExpiresAfterTenMinutes(t *testing.T) {
	f := newFakeAccounts(t)
	s, path, now := newAccountService(t, f, AccountSettings{ClientID: testClientID})
	early := authorize(t, s).Get("state")
	*now = now.Add(pendingTTL - time.Second)
	if got := callback(t, s, url.Values{"code": {"c"}, "state": {early}}); got != settingsURL {
		t.Errorf("before 10 min: %q, want %q", got, settingsURL)
	}
	late := authorize(t, s).Get("state")
	*now = now.Add(pendingTTL)
	if got := callback(t, s, url.Values{"code": {"c"}, "state": {late}}); got != errorURL("expired") {
		t.Errorf("after 10 min: %q, want %q", got, errorURL("expired"))
	}
	if n := len(f.requests()); n != 1 {
		t.Errorf("%d token requests, want 1", n)
	}
	if load(t, path).Account.Token == nil {
		t.Error("the first sign-in's token wasn't saved")
	}
}

func TestDeniedSignInSaysWhy(t *testing.T) {
	f := newFakeAccounts(t)
	s, path, _ := newAccountService(t, f, AccountSettings{ClientID: testClientID})
	state := authorize(t, s).Get("state")
	q := url.Values{"error": {"access_denied"}, "state": {state}}
	if got := callback(t, s, q); got != errorURL("access_denied") {
		t.Errorf("redirect %q, want %q", got, errorURL("access_denied"))
	}
	if n := len(f.requests()); n != 0 {
		t.Errorf("%d token requests, want none", n)
	}
	if load(t, path).Account.Token != nil {
		t.Error("a token was saved")
	}
	state = authorize(t, s).Get("state")
	q = url.Values{"error": {"<b>Denied</b>"}, "state": {state}}
	if got := callback(t, s, q); got != errorURL("denied") {
		t.Errorf("odd error: redirect %q, want %q", got, errorURL("denied"))
	}
}

func TestFailedExchangeSaysSo(t *testing.T) {
	f := newFakeAccounts(t)
	f.fail = true
	s, path, _ := newAccountService(t, f, AccountSettings{ClientID: testClientID})
	state := authorize(t, s).Get("state")
	if got := callback(t, s, url.Values{"code": {"c"}, "state": {state}}); got != errorURL("exchange_failed") {
		t.Errorf("redirect %q, want %q", got, errorURL("exchange_failed"))
	}
	if load(t, path).Account.Token != nil {
		t.Error("a token was saved")
	}
}

func TestClientIDChangedDuringSignInIsRefused(t *testing.T) {
	f := newFakeAccounts(t)
	s, path, _ := newAccountService(t, f, AccountSettings{ClientID: testClientID})
	state := authorize(t, s).Get("state")
	call(t, s, http.MethodPut, "/desktop/spotify/settings", `{"account":{"clientId":"other-client"}}`)
	if got := callback(t, s, url.Values{"code": {"c"}, "state": {state}}); got != errorURL("client_id_changed") {
		t.Errorf("redirect %q, want %q", got, errorURL("client_id_changed"))
	}
	if load(t, path).Account.Token != nil {
		t.Error("a token was saved")
	}
}

func TestAuthorizeNeedsClientIDAndJSON(t *testing.T) {
	f := newFakeAccounts(t)
	s, _, _ := newAccountService(t, f, AccountSettings{})
	if r := callAs(t, s, http.MethodPost, "/desktop/spotify/authorize", "{}", "application/json"); r.status != http.StatusConflict {
		t.Errorf("no client ID: status %d, want 409", r.status)
	}
	s, _, _ = newAccountService(t, f, AccountSettings{ClientID: testClientID})
	if r := callAs(t, s, http.MethodPost, "/desktop/spotify/authorize", "x", "text/plain"); r.status != http.StatusUnsupportedMediaType {
		t.Errorf("text/plain: status %d, want 415", r.status)
	}
	if r := callAs(t, s, http.MethodDelete, "/desktop/spotify/account", "x", "text/plain"); r.status != http.StatusUnsupportedMediaType {
		t.Errorf("text/plain disconnect: status %d, want 415", r.status)
	}
}

// expiredToken is a saved token that needs refreshing before use.
func expiredToken() *oauth2.Token {
	return &oauth2.Token{AccessToken: "access-0", TokenType: "Bearer", RefreshToken: "refresh-0", Expiry: time.Now().Add(-time.Minute)}
}

func TestRefreshedTokenIsSaved(t *testing.T) {
	for _, tc := range []struct {
		name    string
		refresh any
		want    string
	}{
		{"rotated", "refresh-1", "refresh-1"},
		{"unchanged", nil, "refresh-0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeAccounts(t)
			f.reply = map[string]any{"access_token": "access-1", "token_type": "Bearer", "expires_in": 3600}
			if tc.refresh != nil {
				f.reply["refresh_token"] = tc.refresh
			}
			s, path, _ := newAccountService(t, f, AccountSettings{ClientID: testClientID, Token: expiredToken()})
			ts, err := s.TokenSource()
			if err != nil {
				t.Fatal(err)
			}
			tok, err := ts.Token()
			if err != nil {
				t.Fatal(err)
			}
			if tok.AccessToken != "access-1" {
				t.Errorf("access token %q, want access-1", tok.AccessToken)
			}
			if got := f.requests()[0].Get("refresh_token"); got != "refresh-0" {
				t.Errorf("refreshed with %q, want refresh-0", got)
			}
			saved := load(t, path).Account.Token
			if saved.AccessToken != "access-1" || saved.RefreshToken != tc.want {
				t.Errorf("saved %q and %q, want access-1 and %q", saved.AccessToken, saved.RefreshToken, tc.want)
			}
		})
	}
}

func TestCallersShareOneRefresh(t *testing.T) {
	f := newFakeAccounts(t)
	s, path, _ := newAccountService(t, f, AccountSettings{ClientID: testClientID, Token: expiredToken()})
	a, err := s.TokenSource()
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.TokenSource()
	if err != nil {
		t.Fatal(err)
	}
	for _, ts := range []oauth2.TokenSource{a, b} {
		if tok, err := ts.Token(); err != nil || tok.AccessToken != "access-1" {
			t.Fatalf("token %v, %v; want access-1", tok, err)
		}
	}
	if n := len(f.requests()); n != 1 {
		t.Errorf("%d refreshes, want 1", n)
	}
	if got := load(t, path).Account.Token.RefreshToken; got != "refresh-1" {
		t.Errorf("saved refresh token %q, want refresh-1", got)
	}
}

func TestDisconnectForgetsTheToken(t *testing.T) {
	f := newFakeAccounts(t)
	s, path, _ := newAccountService(t, f, AccountSettings{ClientID: testClientID, Token: expiredToken(), Scopes: "user-library-read"})
	ts, err := s.TokenSource()
	if err != nil {
		t.Fatal(err)
	}
	if r := callAs(t, s, http.MethodDelete, "/desktop/spotify/account", "{}", "application/json"); r.status != http.StatusNoContent {
		t.Fatalf("disconnect: status %d", r.status)
	}
	got := load(t, path).Account
	if got.Token != nil || got.Scopes != "" || got.ClientID != testClientID {
		t.Errorf("saved account %+v, want the client ID and no token", got)
	}
	if _, err := ts.Token(); !errors.Is(err, ErrDisconnected) {
		t.Errorf("earlier token source: %v, want ErrDisconnected", err)
	}
	if _, err := s.TokenSource(); !errors.Is(err, ErrDisconnected) {
		t.Errorf("token source: %v, want ErrDisconnected", err)
	}
	if n := len(f.requests()); n != 0 {
		t.Errorf("%d token requests, want none", n)
	}
}

func TestClientIDSettings(t *testing.T) {
	f := newFakeAccounts(t)
	s, path, _ := newAccountService(t, f, AccountSettings{ClientID: testClientID, Token: expiredToken()})

	r := call(t, s, http.MethodGet, "/desktop/spotify/settings", "")
	if strings.Contains(r.body, "access-0") || strings.Contains(r.body, "refresh-0") {
		t.Errorf("settings show the token: %s", r.body)
	}
	var v settingsView
	decode(t, r, &v)
	if v.Account.ClientID != testClientID {
		t.Errorf("clientId %q, want %q", v.Account.ClientID, testClientID)
	}

	// The same client ID, or none sent, keeps the account connected.
	for _, body := range []string{
		`{"account":{"clientId":" ` + testClientID + ` "}}`,
		`{"soloist":{"mode":"off"}}`,
	} {
		if r := call(t, s, http.MethodPut, "/desktop/spotify/settings", body); r.status != http.StatusOK {
			t.Fatalf("%s: status %d: %s", body, r.status, r.body)
		}
		if got := load(t, path).Account; got.ClientID != testClientID || got.Token == nil {
			t.Errorf("%s: saved %+v, want the account kept", body, got)
		}
	}

	// Another client ID drops the token, which only the old one could use.
	call(t, s, http.MethodPut, "/desktop/spotify/settings", `{"account":{"clientId":"other-client"}}`)
	if got := load(t, path).Account; got.ClientID != "other-client" || got.Token != nil {
		t.Errorf("saved %+v, want other-client and no token", got)
	}
	var st stateView
	decode(t, call(t, s, http.MethodGet, "/desktop/spotify/state", ""), &st)
	if !st.Account.Configured || st.Account.Connected {
		t.Errorf("state account %+v, want configured and not connected", st.Account)
	}
}

func TestTokenWithoutClientIDIsDropped(t *testing.T) {
	path := filepath.Join(t.TempDir(), SettingsFile)
	if err := (Settings{Account: AccountSettings{Token: expiredToken()}}).Save(path, testSecretsKey); err != nil {
		t.Fatal(err)
	}
	if got := load(t, path).Account.Token; got != nil {
		t.Errorf("token %+v, want none without a client ID", got)
	}
}
