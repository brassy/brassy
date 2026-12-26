package spotify

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
	"golang.org/x/oauth2"
)

const (
	// pendingTTL is how long a sign-in may take, from the consent page to the callback.
	pendingTTL = 10 * time.Minute
	// maxPending caps the sign-ins waiting for their callback; the oldest is dropped first.
	maxPending = 8
	// exchangeTimeout bounds the token exchange after the callback.
	exchangeTimeout = 15 * time.Second
	// callbackPath is where Spotify sends the browser back, on the app's proxy.
	callbackPath = "/desktop/spotify/callback"
)

// scopes are what the remote needs: read and control playback on the account's devices, read
// the playlists and Liked Songs that the Spotify page lists tracks from, read what played
// last and the most played artists, which the page shows when nothing plays, and change the
// library: save tracks, albums and shows, follow artists and playlists, add to playlists and
// upload a playlist's cover.
var scopes = []string{
	"user-read-playback-state",
	"user-modify-playback-state",
	"user-read-currently-playing",
	"playlist-read-private",
	"playlist-read-collaborative",
	"user-library-read",
	"user-read-recently-played",
	"user-top-read",
	"playlist-modify-public",
	"playlist-modify-private",
	"user-library-modify",
	"user-follow-read",
	"user-follow-modify",
	"ugc-image-upload",
}

// spotifyEndpoint is Spotify's accounts service. A PKCE client has no secret, so the client ID goes
// in the request body.
var spotifyEndpoint = oauth2.Endpoint{
	AuthURL:       "https://accounts.spotify.com/authorize",
	DeviceAuthURL: "https://accounts.spotify.com/oauth2/device/authorize",
	TokenURL:      "https://accounts.spotify.com/api/token",
	AuthStyle:     oauth2.AuthStyleInParams,
}

// ErrDisconnected means no account is connected, or it was disconnected while a request was
// under way.
var ErrDisconnected = errors.New("no Spotify account connected")

// errClientIDChanged refuses a sign-in started with a client ID that has since been replaced.
var errClientIDChanged = errors.New("the client ID changed during the sign-in")

// signIn is a sign-in waiting for its callback.
type signIn struct {
	verifier string
	clientID string
	expires  time.Time
}

// signIns holds the pending sign-ins by their state parameter. Each state is used once.
type signIns struct {
	mu      sync.Mutex
	now     func() time.Time
	pending map[string]signIn
}

func (p *signIns) add(state string, s signIn) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	var oldest string
	for k, v := range p.pending {
		if !now.Before(v.expires) {
			delete(p.pending, k)
		} else if oldest == "" || v.expires.Before(p.pending[oldest].expires) {
			oldest = k
		}
	}
	if len(p.pending) >= maxPending {
		delete(p.pending, oldest)
	}
	p.pending[state] = s
}

// take removes the sign-in for state and returns it, unless it is unknown or expired.
func (p *signIns) take(state string) (signIn, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	s, ok := p.pending[state]
	delete(p.pending, state)
	if !ok || !p.now().Before(s.expires) {
		return signIn{}, false
	}
	return s, true
}

// redirectURI is the callback registered in the user's Spotify developer app. Spotify allows
// plain http only on a loopback IP address, not on "localhost".
func (s *Service) redirectURI() string {
	return "http://127.0.0.1:" + strconv.Itoa(s.opts.Port) + callbackPath
}

func (s *Service) oauthConfig(clientID string) *oauth2.Config {
	return &oauth2.Config{
		ClientID:    clientID,
		Endpoint:    s.endpoint,
		RedirectURL: s.redirectURI(),
		Scopes:      scopes,
	}
}

// authorizeView is the answer to POST /desktop/spotify/authorize.
type authorizeView struct {
	URL string `json:"url"`
}

// serveAuthorize starts a sign-in and answers the URL of Spotify's consent page.
func (s *Service) serveAuthorize(w http.ResponseWriter, r *http.Request) {
	if !requireJSON(w, r) {
		return
	}
	s.mu.Lock()
	clientID := s.settings.Account.ClientID
	s.mu.Unlock()
	if clientID == "" {
		http.Error(w, "no Spotify client ID set", http.StatusConflict)
		return
	}
	// A verifier is 32 random bytes, which also makes a state no one can guess.
	state := oauth2.GenerateVerifier()
	verifier := oauth2.GenerateVerifier()
	s.signIns.add(state, signIn{verifier: verifier, clientID: clientID, expires: s.signIns.now().Add(pendingTTL)})
	u := s.oauthConfig(clientID).AuthCodeURL(state, oauth2.S256ChallengeOption(verifier))
	writeJSON(w, http.StatusOK, authorizeView{URL: u})
}

// serveCallback finishes a sign-in: Spotify sends the browser here with a code, or an error. It
// sends the page back to the app's Settings on the origin that holds the Brassy session.
func (s *Service) serveCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	pending, ok := s.signIns.take(q.Get("state"))
	switch {
	case !ok:
		s.backToSettings(w, r, "expired")
	case q.Get("error") != "":
		s.backToSettings(w, r, errorCode(q.Get("error")))
	case q.Get("code") == "":
		s.backToSettings(w, r, "no_code")
	default:
		ctx, cancel := context.WithTimeout(r.Context(), exchangeTimeout)
		defer cancel()
		tok, err := s.oauthConfig(pending.clientID).
			Exchange(ctx, q.Get("code"), oauth2.VerifierOption(pending.verifier))
		if err != nil {
			log.Warn().Err(err).Msg("spotify: token exchange")
			s.backToSettings(w, r, "exchange_failed")
			return
		}
		switch err := s.connect(pending.clientID, tok); {
		case errors.Is(err, errClientIDChanged):
			log.Info().Msg("spotify: sign-in dropped, the client ID changed")
			s.backToSettings(w, r, "client_id_changed")
			return
		case err != nil:
			log.Error().Err(err).Msg("spotify: save the account")
			s.backToSettings(w, r, "save_failed")
			return
		}
		log.Info().Msg("spotify: account connected")
		s.backToSettings(w, r, "")
	}
}

// errorCode passes on an OAuth error code, such as access_denied, and nothing else Spotify's
// redirect might carry.
func errorCode(e string) string {
	if len(e) > 64 || strings.Trim(e, "abcdefghijklmnopqrstuvwxyz_") != "" {
		return "denied"
	}
	return e
}

// backToSettings redirects to the Spotify section of Settings, with spotify_error when the
// sign-in failed.
func (s *Service) backToSettings(w http.ResponseWriter, r *http.Request, failure string) {
	u := url.URL{
		Scheme:   "http",
		Host:     "localhost:" + strconv.Itoa(s.opts.Port),
		Path:     "/settings",
		Fragment: "spotify",
	}
	if failure != "" {
		u.RawQuery = url.Values{"spotify_error": {failure}}.Encode()
	}
	http.Redirect(w, r, u.String(), http.StatusFound)
}

// connect saves the token of a finished sign-in. A client ID changed since the sign-in started
// makes the token useless, so it is refused.
func (s *Service) connect(clientID string, tok *oauth2.Token) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.settings.Account.ClientID != clientID {
		return errClientIDChanged
	}
	next := s.settings
	next.Account.Token = tok
	// The saved token loses its scope, so the grant is kept beside it to tell a sign-in made
	// before a scope was added. A response without one grants what was asked (RFC 6749 section 5.1).
	if granted, ok := tok.Extra("scope").(string); ok {
		next.Account.Scopes = granted
	} else {
		next.Account.Scopes = strings.Join(scopes, " ")
	}
	next.secretsChanged()
	if err := next.Save(s.opts.SettingsPath, s.opts.SecretsKey); err != nil {
		return err
	}
	s.settings = next
	s.accountGen++
	return nil
}

// serveDisconnect forgets the account's token. The client ID stays.
func (s *Service) serveDisconnect(w http.ResponseWriter, r *http.Request) {
	if !requireJSON(w, r) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.settings
	if next.Account.Token != nil {
		next.secretsChanged()
		// The grant goes with its token: a sealed one this Mac can't open keeps its own.
		next.Account.Scopes = ""
	}
	next.Account.Token = nil
	if err := next.Save(s.opts.SettingsPath, s.opts.SecretsKey); err != nil {
		log.Error().Err(err).Msg("spotify: save settings")
		http.Error(w, "couldn't save the settings", http.StatusInternalServerError)
		return
	}
	s.settings = next
	s.accountGen++
	log.Info().Msg("spotify: account disconnected")
	w.WriteHeader(http.StatusNoContent)
}

// TokenSource returns the connected account's tokens, refreshed when they expire. A refreshed
// token is saved before it is used, since Spotify may rotate the refresh token and the old one
// then stops working. All callers share one source per sign-in, so a refresh token is used once.
// The source fails with ErrDisconnected once the account is disconnected or connected again;
// TokenSource fails with it when no account is connected.
func (s *Service) TokenSource() (oauth2.TokenSource, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ts, err := s.tokenSourceLocked()
	if err != nil {
		return nil, err
	}
	return ts, nil
}

func (s *Service) tokenSourceLocked() (*savingSource, error) {
	a := s.settings.Account
	if a.Token == nil {
		return nil, ErrDisconnected
	}
	if s.tokens == nil || s.tokens.gen != s.accountGen {
		gen := s.accountGen
		s.tokens = &savingSource{
			gen:     gen,
			current: func() bool { return s.isCurrent(&s.accountGen, gen) },
			save:    func(tok *oauth2.Token) error { return s.saveToken(gen, tok) },
			base:    s.oauthConfig(a.ClientID).TokenSource(s.ctx, a.Token),
			last:    a.Token,
		}
	}
	return s.tokens, nil
}

// savingSource saves each new token from base, as long as the sign-in it was made for, numbered
// gen, is still the current one.
type savingSource struct {
	gen     uint64
	current func() bool
	save    func(*oauth2.Token) error
	mu      sync.Mutex
	base    oauth2.TokenSource
	last    *oauth2.Token
}

func (t *savingSource) Token() (*oauth2.Token, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.current() {
		return nil, ErrDisconnected
	}
	tok, err := t.base.Token()
	if err != nil {
		return nil, err
	}
	if tok.AccessToken == t.last.AccessToken && tok.RefreshToken == t.last.RefreshToken {
		return tok, nil
	}
	if err := t.save(tok); err != nil {
		return nil, err
	}
	t.last = tok
	return tok, nil
}

// isCurrent reports whether counter, accountGen or privateGen, is still at gen.
func (s *Service) isCurrent(counter *uint64, gen uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return *counter == gen
}

// dropToken forgets the token that Spotify no longer takes, unless the account changed since gen.
func (s *Service) dropToken(gen uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.accountGen != gen {
		return
	}
	next := s.settings
	next.Account.Token, next.Account.Scopes = nil, ""
	// Forget it in memory even when saving fails, so the page offers a new sign-in.
	if err := next.Save(s.opts.SettingsPath, s.opts.SecretsKey); err != nil {
		log.Error().Err(err).Msg("spotify: save settings")
	}
	s.settings = next
	s.accountGen++
}

// saveToken saves a refreshed token, unless the account changed since gen.
func (s *Service) saveToken(gen uint64, tok *oauth2.Token) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.accountGen != gen {
		return ErrDisconnected
	}
	next := s.settings
	next.Account.Token = tok
	if err := next.Save(s.opts.SettingsPath, s.opts.SecretsKey); err != nil {
		return err
	}
	s.settings = next
	return nil
}

// hasScopes reports whether the granted scopes, space-separated, include every one in scopes.
func hasScopes(granted string) bool {
	have := strings.Fields(granted)
	for _, want := range scopes {
		if !slices.Contains(have, want) {
			return false
		}
	}
	return true
}

// hasAllOf reports whether the granted scopes, space-separated, include every one of want.
func hasAllOf(granted string, want ...string) bool {
	have := strings.Fields(granted)
	for _, w := range want {
		if !slices.Contains(have, w) {
			return false
		}
	}
	return true
}
