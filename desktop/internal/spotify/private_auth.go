package spotify

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/rs/zerolog/log"
	"golang.org/x/oauth2"
)

// desktopClientID is the client ID of Spotify's own desktop app, which is no secret. The private
// API refuses the tokens of a developer app.
const desktopClientID = "65b708073fc0480ea92a077233ca87bd"

// privateScopes are Mystify's, without the two for playing audio. They are enough for the
// private Home (seen 2026-12-26); whether it needs all of them is to verify.
var privateScopes = []string{
	"playlist-read-private",
	"playlist-modify-private",
	"playlist-modify-public",
	"ugc-image-upload",
	"user-read-private",
	"user-read-email",
	"user-library-read",
	"user-follow-read",
	"user-follow-modify",
	"user-read-playback-state",
	"user-modify-playback-state",
}

// How the sign-in to the private API stands. Before any sign-in it is empty.
const (
	signInPending  = "pending"
	signInApproved = "approved"
	signInExpired  = "expired"
	signInDenied   = "denied"
	// signInFailed is any other end: Spotify can't be reached, or the token can't be saved.
	signInFailed = "failed"
)

// deviceSignIn is a sign-in waiting for the user to approve its code, or one that ended without a
// token. An approved one is dropped, since the saved token says it.
type deviceSignIn struct {
	status string
	cancel context.CancelFunc
}

func (s *Service) privateOAuth() *oauth2.Config {
	return &oauth2.Config{ClientID: desktopClientID, Endpoint: s.endpoint, Scopes: privateScopes}
}

// accountsContext bounds each request oauth2 makes with it; DeviceAuth ignores a deadline.
func accountsContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, oauth2.HTTPClient, &http.Client{Timeout: exchangeTimeout})
}

// privateSignInView is the answer to POST /desktop/spotify/private/signin: the code to approve and
// where. VerificationURIComplete has the code in it, and is empty when Spotify gives none.
type privateSignInView struct {
	UserCode                string    `json:"userCode"`
	VerificationURI         string    `json:"verificationUri"`
	VerificationURIComplete string    `json:"verificationUriComplete"`
	ExpiresAt               time.Time `json:"expiresAt"`
}

// servePrivateSignIn starts a sign-in to the private API and waits for its approval in the
// background. It replaces a sign-in still waiting; a saved token stays until the new one comes.
func (s *Service) servePrivateSignIn(w http.ResponseWriter, r *http.Request) {
	if !requireJSON(w, r) {
		return
	}
	cfg := s.privateOAuth()
	da, err := cfg.DeviceAuth(accountsContext(r.Context()))
	if err == nil && (da.DeviceCode == "" || da.UserCode == "" || da.VerificationURI == "") {
		err = errors.New("the answer has no code or address")
	}
	if err != nil {
		log.Warn().Err(err).Msg("spotify: start the private API sign-in")
		http.Error(w, "couldn't start the sign-in with Spotify", http.StatusBadGateway)
		return
	}
	if da.Expiry.IsZero() {
		da.Expiry = time.Now().Add(pendingTTL)
	}
	ctx, cancel := context.WithCancel(accountsContext(s.ctx))
	in := &deviceSignIn{status: signInPending, cancel: cancel}
	s.mu.Lock()
	s.dropPrivateSignInLocked()
	s.privateSignIn = in
	s.mu.Unlock()
	go func() {
		defer cancel()
		tok, err := cfg.DeviceAccessToken(ctx, da)
		s.endPrivateSignIn(in, da.Expiry, tok, err)
	}()
	writeJSON(w, http.StatusOK, privateSignInView{
		UserCode:                da.UserCode,
		VerificationURI:         da.VerificationURI,
		VerificationURIComplete: da.VerificationURIComplete,
		ExpiresAt:               da.Expiry,
	})
}

// dropPrivateSignInLocked stops waiting for a sign-in, whose token is then not saved.
func (s *Service) dropPrivateSignInLocked() {
	if s.privateSignIn != nil {
		s.privateSignIn.cancel()
		s.privateSignIn = nil
	}
}

// endPrivateSignIn saves the token of an approved sign-in or keeps why there is none, unless the
// sign-in was dropped.
func (s *Service) endPrivateSignIn(in *deviceSignIn, expiry time.Time, tok *oauth2.Token, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.privateSignIn != in {
		return
	}
	if err != nil {
		in.status = signInFailure(err, expiry)
		log.Warn().Err(err).Str("status", in.status).Msg("spotify: private API sign-in")
		return
	}
	next := s.settings
	next.PrivateToken = tok
	next.secretsChanged()
	if err := next.Save(s.opts.SettingsPath, s.opts.SecretsKey); err != nil {
		in.status = signInFailed
		log.Error().Err(err).Msg("spotify: save the private API sign-in")
		return
	}
	s.settings = next
	s.privateGen++
	s.privateSignIn = nil
	log.Info().Msg("spotify: signed in to the private API")
}

func signInFailure(err error, expiry time.Time) string {
	var code string
	if re, ok := errors.AsType[*oauth2.RetrieveError](err); ok {
		code = re.ErrorCode
	}
	switch {
	case code == "access_denied":
		return signInDenied
	// The clock tells the code's end from a single request that timed out.
	case code == "expired_token", !time.Now().Before(expiry):
		return signInExpired
	default:
		return signInFailed
	}
}

// privateStatusView is GET /desktop/spotify/private/signin. Status is how the last sign-in stands
// or ended; SignedIn says whether a token is saved, which may be from an earlier one.
type privateStatusView struct {
	Status   string `json:"status"`
	SignedIn bool   `json:"signedIn"`
}

func (s *Service) servePrivateStatus(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	v := privateStatusView{SignedIn: s.settings.PrivateToken != nil}
	switch {
	case s.privateSignIn != nil:
		v.Status = s.privateSignIn.status
	case v.SignedIn:
		v.Status = signInApproved
	}
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, v)
}

// servePrivateSignOut forgets the private API's token and stops a sign-in under way. The account
// of the Web API stays connected.
func (s *Service) servePrivateSignOut(w http.ResponseWriter, r *http.Request) {
	if !requireJSON(w, r) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dropPrivateSignInLocked()
	if s.settings.PrivateToken != nil {
		next := s.settings
		next.PrivateToken = nil
		next.secretsChanged()
		if err := next.Save(s.opts.SettingsPath, s.opts.SecretsKey); err != nil {
			log.Error().Err(err).Msg("spotify: save settings")
			http.Error(w, "couldn't save the settings", http.StatusInternalServerError)
			return
		}
		s.settings = next
		s.privateGen++
		log.Info().Msg("spotify: signed out of the private API")
	}
	w.WriteHeader(http.StatusNoContent)
}

// privateTokenSourceLocked is tokenSourceLocked for the private API's token.
func (s *Service) privateTokenSourceLocked() (*savingSource, error) {
	tok := s.settings.PrivateToken
	if tok == nil {
		return nil, ErrDisconnected
	}
	if s.privateTokens == nil || s.privateTokens.gen != s.privateGen {
		gen := s.privateGen
		s.privateTokens = &savingSource{
			gen:     gen,
			current: func() bool { return s.isCurrent(&s.privateGen, gen) },
			save:    func(tok *oauth2.Token) error { return s.savePrivateToken(gen, tok) },
			base:    s.privateOAuth().TokenSource(accountsContext(s.ctx), tok),
			last:    tok,
		}
	}
	return s.privateTokens, nil
}

// savePrivateToken saves a refreshed token, unless the sign-in changed since gen.
func (s *Service) savePrivateToken(gen uint64, tok *oauth2.Token) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.privateGen != gen {
		return ErrDisconnected
	}
	next := s.settings
	next.PrivateToken = tok
	if err := next.Save(s.opts.SettingsPath, s.opts.SecretsKey); err != nil {
		return err
	}
	s.settings = next
	return nil
}
