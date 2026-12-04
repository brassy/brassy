package spotify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
	"golang.org/x/oauth2"

	"github.com/tallica/music-server/desktop/internal/soloist"
)

const (
	// maxBody caps a request body; an API key and a path fit with room to spare.
	maxBody = 16 << 10
	// sendTimeout bounds a command sent to Soloist.
	sendTimeout = 5 * time.Second
)

// Options are where the service keeps its files, and the device name it falls back to.
type Options struct {
	// SettingsPath is spotify.json (SettingsPath).
	SettingsPath string
	// DataDir and CacheDir are a launched Soloist's data and cache dirs.
	DataDir  string
	CacheDir string
	// DefaultDeviceName is the Soloist device name when none is saved: the computer's name.
	DefaultDeviceName string
	// Port is the app's proxy port, which the sign-in's redirect URI uses.
	Port int
}

// Service runs the Soloist runner for the saved settings, signs in to the Spotify account and
// serves the /desktop/spotify/ routes. A change to the Soloist settings replaces the runner.
type Service struct {
	opts     Options
	goarch   string
	mux      *http.ServeMux
	endpoint oauth2.Endpoint
	signIns  signIns

	ctx      context.Context
	mu       sync.Mutex
	settings Settings
	runner   *soloist.Runner
	cancel   context.CancelFunc
	done     chan struct{}
	// accountGen counts connects and disconnects, so a token source of an earlier sign-in stops.
	accountGen uint64
	// tokens is the one token source for the current sign-in (TokenSource).
	tokens *savingSource
}

// New loads the settings and starts the runner for them; it runs until ctx is cancelled or Stop.
func New(ctx context.Context, opts Options) (*Service, error) {
	settings, err := LoadSettings(opts.SettingsPath)
	if err != nil {
		return nil, err
	}
	s := &Service{
		opts:     opts,
		goarch:   runtime.GOARCH,
		endpoint: spotifyEndpoint,
		signIns:  signIns{now: time.Now, pending: map[string]signIn{}},
		ctx:      ctx,
		settings: settings,
	}
	s.mux = http.NewServeMux()
	s.mux.HandleFunc("GET /desktop/spotify/state", s.serveState)
	s.mux.HandleFunc("GET /desktop/spotify/settings", s.serveSettings)
	s.mux.HandleFunc("PUT /desktop/spotify/settings", s.saveSettings)
	s.mux.HandleFunc("POST /desktop/spotify/soloist", s.serveCommand)
	s.mux.HandleFunc("POST /desktop/spotify/authorize", s.serveAuthorize)
	s.mux.HandleFunc("GET "+callbackPath, s.serveCallback)
	s.mux.HandleFunc("DELETE /desktop/spotify/account", s.serveDisconnect)
	s.mu.Lock()
	s.restartLocked()
	s.mu.Unlock()
	return s, nil
}

// Stop stops the runner and returns once a launched Soloist has exited.
func (s *Service) Stop() {
	s.mu.Lock()
	s.cancel()
	done := s.done
	s.mu.Unlock()
	<-done
}

func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

// restartLocked replaces the runner with one for the current settings. The new one starts once
// the old one has stopped, so two launched Soloists never share the data dir.
func (s *Service) restartLocked() {
	r := soloist.NewRunner(s.runnerConfig())
	ctx, cancel := context.WithCancel(s.ctx)
	done := make(chan struct{})
	prevCancel, prevDone := s.cancel, s.done
	s.runner, s.cancel, s.done = r, cancel, done
	go func() {
		defer close(done)
		if prevCancel != nil {
			prevCancel()
			<-prevDone
		}
		if ctx.Err() == nil {
			r.Run(ctx)
		}
	}()
}

func (s *Service) runnerConfig() soloist.Config {
	so := s.settings.Soloist
	return soloist.Config{
		Mode:       so.Mode,
		Binary:     so.Path,
		APIKey:     so.APIKey,
		DeviceName: s.deviceName(),
		DataDir:    s.opts.DataDir,
		CacheDir:   s.opts.CacheDir,
		Addr:       so.Addr,
	}
}

// deviceName is the saved device name, or the default.
func (s *Service) deviceName() string {
	if s.settings.Soloist.DeviceName != "" {
		return s.settings.Soloist.DeviceName
	}
	return s.opts.DefaultDeviceName
}

func (s *Service) currentRunner() *soloist.Runner {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.runner
}

// stateView is GET /desktop/spotify/state.
type stateView struct {
	Soloist soloist.Status `json:"soloist"`
	Account accountState   `json:"account"`
}

// accountState says whether a client ID is set and an account connected, never the token.
type accountState struct {
	Configured bool `json:"configured"`
	Connected  bool `json:"connected"`
	// RedirectURI is what the user registers in their Spotify developer app.
	RedirectURI string `json:"redirectUri"`
}

func (s *Service) serveState(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	a := s.settings.Account
	runner := s.runner
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, stateView{
		Soloist: runner.Status(),
		Account: accountState{
			Configured:  a.ClientID != "",
			Connected:   a.Token != nil,
			RedirectURI: s.redirectURI(),
		},
	})
}

// settingsView is GET /desktop/spotify/settings. It says whether a key is saved, never the key.
type settingsView struct {
	Soloist soloistView `json:"soloist"`
	Account accountView `json:"account"`
}

type accountView struct {
	ClientID string `json:"clientId"`
}

type soloistView struct {
	Mode       soloist.Mode `json:"mode"`
	Path       string       `json:"path"`
	HasAPIKey  bool         `json:"hasApiKey"`
	DeviceName string       `json:"deviceName"`
	Addr       string       `json:"addr"`
	// LaunchSupported is false on an Intel Mac, which has no Soloist build.
	LaunchSupported bool `json:"launchSupported"`
}

func (s *Service) viewLocked() settingsView {
	so := s.settings.Soloist
	return settingsView{Soloist: soloistView{
		Mode:            so.Mode,
		Path:            so.Path,
		HasAPIKey:       so.APIKey != "",
		DeviceName:      s.deviceName(),
		Addr:            so.Addr,
		LaunchSupported: s.goarch == "arm64",
	}, Account: accountView{ClientID: s.settings.Account.ClientID}}
}

func (s *Service) serveSettings(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	v := s.viewLocked()
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, v)
}

// settingsUpdate is the body of PUT /desktop/spotify/settings: the GET shape, plus apiKey when it
// changes. An apiKey left out keeps the saved key; an empty one removes it. A section left out
// keeps its saved settings.
type settingsUpdate struct {
	Soloist *soloistUpdate `json:"soloist"`
	Account *accountView   `json:"account"`
}

type soloistUpdate struct {
	Mode       soloist.Mode `json:"mode"`
	Path       string       `json:"path"`
	APIKey     *string      `json:"apiKey"`
	DeviceName string       `json:"deviceName"`
	Addr       string       `json:"addr"`
}

func (s *Service) saveSettings(w http.ResponseWriter, r *http.Request) {
	var req settingsUpdate
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Soloist == nil && req.Account == nil {
		http.Error(w, "nothing to save", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.settings
	if req.Soloist != nil {
		var err error
		if next.Soloist, err = s.soloistSettings(*req.Soloist); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	accountChanged := false
	if req.Account != nil {
		// A token is only good with the client ID it was issued to.
		if id := strings.TrimSpace(req.Account.ClientID); id != next.Account.ClientID {
			next.Account = AccountSettings{ClientID: id}
			accountChanged = true
		}
	}
	if err := next.Save(s.opts.SettingsPath); err != nil {
		log.Error().Err(err).Msg("spotify: save settings")
		http.Error(w, "couldn't save the settings", http.StatusInternalServerError)
		return
	}
	s.settings = next
	if accountChanged {
		s.accountGen++
		log.Info().Bool("clientId", next.Account.ClientID != "").Msg("spotify: client ID saved")
	}
	if req.Soloist != nil {
		// Restarting even when nothing changed lets a Soloist build replaced at the same path,
		// after the old one expired, start without other changes.
		s.restartLocked()
		log.Info().Str("mode", string(next.Soloist.Mode)).Msg("spotify: Soloist settings saved")
	}
	writeJSON(w, http.StatusOK, s.viewLocked())
}

// soloistSettings makes the Soloist settings from an update. The default device name is kept
// unsaved, so it follows the computer's name.
func (s *Service) soloistSettings(req soloistUpdate) (SoloistSettings, error) {
	next := SoloistSettings{
		Mode:       req.Mode,
		Path:       req.Path,
		APIKey:     s.settings.Soloist.APIKey,
		DeviceName: req.DeviceName,
		Addr:       req.Addr,
	}
	if req.APIKey != nil {
		next.APIKey = *req.APIKey
	}
	next = next.trim()
	if next.DeviceName == s.opts.DefaultDeviceName {
		next.DeviceName = ""
	}
	return next, next.validate()
}

// commandRequest is the body of POST /desktop/spotify/soloist.
type commandRequest struct {
	Command    string `json:"command"`
	PositionMS *int64 `json:"positionMs"`
	Volume     *int   `json:"volume"`
	Enabled    *bool  `json:"enabled"`
	URI        string `json:"uri"`
}

// command turns the request into a Soloist command carrying only the argument its name takes.
// Names outside Soloist's command list, and missing or out-of-range arguments, are refused.
func (c commandRequest) command() (soloist.Command, error) {
	cmd := soloist.Command{Name: c.Command}
	switch c.Command {
	case soloist.CmdGetAuthState, soloist.CmdGetState, soloist.CmdGetQueue,
		soloist.CmdPause, soloist.CmdSkipNext, soloist.CmdSkipPrev,
		soloist.CmdActivate, soloist.CmdDeactivate:
	case soloist.CmdPlay:
		cmd.URI = c.URI
	case soloist.CmdAddToQueue:
		if c.URI == "" {
			return cmd, errors.New("add_to_queue needs uri")
		}
		cmd.URI = c.URI
	case soloist.CmdSeek:
		if c.PositionMS == nil || *c.PositionMS < 0 {
			return cmd, errors.New("seek needs positionMs of 0 or more")
		}
		cmd.PositionMS = c.PositionMS
	case soloist.CmdSetVolume:
		if c.Volume == nil || *c.Volume < 0 || *c.Volume > 100 {
			return cmd, errors.New("set_volume needs volume from 0 to 100")
		}
		cmd.Volume = c.Volume
	case soloist.CmdSetShuffle, soloist.CmdSetRepeatContext, soloist.CmdSetRepeatTrack:
		if c.Enabled == nil {
			return cmd, fmt.Errorf("%s needs enabled", c.Command)
		}
		cmd.Enabled = c.Enabled
	default:
		return cmd, fmt.Errorf("unknown command %q", c.Command)
	}
	return cmd, nil
}

func (s *Service) serveCommand(w http.ResponseWriter, r *http.Request) {
	var req commandRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	cmd, err := req.command()
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), sendTimeout)
	defer cancel()
	switch err := s.currentRunner().Send(ctx, cmd); {
	case errors.Is(err, soloist.ErrNotConnected):
		http.Error(w, "Soloist isn't connected", http.StatusConflict)
	case err != nil:
		log.Warn().Err(err).Str("command", cmd.Name).Msg("spotify: Soloist command")
		http.Error(w, "Soloist didn't take the command", http.StatusBadGateway)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// decodeJSON decodes a JSON body into v, or answers the error and returns false.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if !requireJSON(w, r) {
		return false
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(v); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return false
	}
	return true
}

// requireJSON answers 415 and returns false unless the request says its body is JSON, which a
// plain form on another site can't send. Routes that take no body still ask for it.
func requireJSON(w http.ResponseWriter, r *http.Request) bool {
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/json" {
		http.Error(w, "want application/json", http.StatusUnsupportedMediaType)
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
