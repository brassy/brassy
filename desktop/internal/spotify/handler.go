package spotify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"runtime"
	"strconv"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
	"golang.org/x/oauth2"

	"github.com/brassy/brassy/desktop/internal/connectname"
	"github.com/brassy/brassy/desktop/internal/soloist"
)

const (
	// maxBody caps a request body; an API key and a path fit with room to spare.
	maxBody = 16 << 10
	// sendTimeout bounds a command sent to Soloist.
	sendTimeout = 5 * time.Second
	// commandTimeout bounds a player command, or a queue request, sent to the Web API.
	commandTimeout = 10 * time.Second
	// contextTimeout bounds a context request, which takes up to 11 Web API calls: 10 pages, after
	// a header for a playlist, or before the account's name for Liked Songs. It bounds a request
	// for what played last too, which takes up to 10: the history, then a header per playlist.
	contextTimeout = 30 * time.Second
	// maxRecent caps the entries of what played last: the last one and 8 other contexts.
	maxRecent = 9
	// maxPlaylistHeaders caps the playlist headers kept for what played last.
	maxPlaylistHeaders = 64
)

// Options are where the service keeps its files, and the device name it falls back to.
type Options struct {
	// SettingsPath is spotify.json (SettingsPath).
	SettingsPath string
	// DataDir and CacheDir are a launched Soloist's data and cache dirs.
	DataDir  string
	CacheDir string
	// DefaultDeviceName is the Soloist device name when none is saved.
	DefaultDeviceName string
	// Port is the app's proxy port, which the sign-in's redirect URI uses.
	Port int
	// SecretsKey seals the API key and the sign-ins in spotify.json (secrets.MachineKey). Without
	// it, sealed secrets load as empty and settings with secrets can't be saved.
	SecretsKey []byte
}

// Service runs the Soloist runner for the saved settings, signs in to the Spotify account and
// serves the /desktop/spotify/ routes. A change to the Soloist settings replaces the runner.
type Service struct {
	opts     Options
	goarch   string
	mux      *http.ServeMux
	endpoint oauth2.Endpoint
	signIns  signIns
	// apiBase is the Web API's address, which tests replace.
	apiBase string
	// privateAPI is the private API's address, which tests replace.
	privateAPI string
	poll       *poller
	pollCancel context.CancelFunc
	pollDone   chan struct{}
	// names gives a device whose Web API name is its id the name its receiver goes by on the LAN.
	names nameResolver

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
	// privateGen and privateTokens are the same for the sign-in to the private API, and
	// privateSignIn is the one under way (private_auth.go).
	privateGen    uint64
	privateTokens *savingSource
	privateSignIn *deviceSignIn
	privateCache  *privateCache
	// playlists keeps the playlist headers that what played last looked up, by URI, for the
	// sign-in playlistsGen, so a new sign-in looks them up again.
	playlists    map[string]PlaylistHeader
	playlistsGen uint64
}

// New loads the settings and starts the runner for them; it runs until ctx is cancelled or Stop.
func New(ctx context.Context, opts Options) (*Service, error) {
	settings, migrate, err := LoadSettings(opts.SettingsPath, opts.SecretsKey)
	if err != nil {
		return nil, err
	}
	if migrate {
		// A failure leaves the plain-text file as it is, until a later save works.
		if err := settings.Save(opts.SettingsPath, opts.SecretsKey); err != nil {
			log.Warn().Err(err).Msg("spotify: seal the saved API key and sign-in")
		} else {
			log.Info().Msg("spotify: sealed the saved API key and sign-in")
		}
	}
	s := &Service{
		opts:         opts,
		goarch:       runtime.GOARCH,
		endpoint:     spotifyEndpoint,
		apiBase:      apiBase,
		privateAPI:   privateAPI,
		privateCache: newPrivateCache(),
		signIns:      signIns{now: time.Now, pending: map[string]signIn{}},
		ctx:          ctx,
		settings:     settings,
		names:        connectname.New(ctx),
	}
	s.mux = http.NewServeMux()
	s.mux.HandleFunc("GET /desktop/spotify/state", s.serveState)
	s.mux.HandleFunc("GET /desktop/spotify/settings", s.serveSettings)
	s.mux.HandleFunc("PUT /desktop/spotify/settings", s.saveSettings)
	s.mux.HandleFunc("POST /desktop/spotify/soloist", s.serveCommand)
	s.mux.HandleFunc("POST /desktop/spotify/authorize", s.serveAuthorize)
	s.mux.HandleFunc("GET "+callbackPath, s.serveCallback)
	s.mux.HandleFunc("DELETE /desktop/spotify/account", s.serveDisconnect)
	s.mux.HandleFunc("POST /desktop/spotify/player/{action}", s.servePlayer)
	s.mux.HandleFunc("POST /desktop/spotify/transfer", s.serveTransfer)
	s.mux.HandleFunc("GET /desktop/spotify/queue", s.serveQueue)
	s.mux.HandleFunc("POST /desktop/spotify/queue", s.serveAddToQueue)
	s.mux.HandleFunc("PUT /desktop/spotify/library", s.serveLibrary(true))
	s.mux.HandleFunc("DELETE /desktop/spotify/library", s.serveLibrary(false))
	s.mux.HandleFunc("GET /desktop/spotify/library/contains", s.serveLibraryContains)
	s.mux.HandleFunc("POST /desktop/spotify/playlists", s.serveCreatePlaylist)
	s.mux.HandleFunc("POST /desktop/spotify/playlists/{id}/items", s.serveAddPlaylistItems)
	s.mux.HandleFunc("PUT /desktop/spotify/playlists/{id}", s.serveUpdatePlaylist)
	s.mux.HandleFunc("PUT /desktop/spotify/playlists/{id}/image", s.serveUploadPlaylistCover)
	s.mux.HandleFunc("DELETE /desktop/spotify/playlists/{id}/items", s.serveRemovePlaylistItems)
	s.mux.HandleFunc("PUT /desktop/spotify/playlists/{id}/items", s.serveReorderPlaylistItems)
	s.mux.HandleFunc("GET /desktop/spotify/context", s.serveContext)
	s.mux.HandleFunc("GET /desktop/spotify/search", s.serveSearch)
	s.mux.HandleFunc("GET /desktop/spotify/artist-albums", s.serveArtistAlbums)
	s.mux.HandleFunc("GET /desktop/spotify/track", s.serveTrack)
	s.mux.HandleFunc("GET /desktop/spotify/recent", s.serveRecent)
	s.mux.HandleFunc("GET /desktop/spotify/playlists", s.servePlaylists)
	s.handlePrivate()
	s.mux.HandleFunc("GET /desktop/spotify/saved-albums", s.serveSavedAlbums)
	s.mux.HandleFunc("GET /desktop/spotify/saved-shows", s.serveSavedShows)
	s.mux.HandleFunc("GET /desktop/spotify/top-artists", s.serveTopArtists)
	s.mux.HandleFunc("GET /desktop/spotify/followed-artists", s.serveFollowedArtists)
	s.mu.Lock()
	s.restartLocked()
	s.mu.Unlock()
	s.poll = newPoller(s.remote)
	pollCtx, pollCancel := context.WithCancel(ctx)
	s.pollCancel, s.pollDone = pollCancel, make(chan struct{})
	go func() {
		defer close(s.pollDone)
		s.poll.run(pollCtx)
	}()
	return s, nil
}

// Stop stops the runner and the poller, and returns once a launched Soloist has exited.
func (s *Service) Stop() {
	s.pollCancel()
	s.mu.Lock()
	s.cancel()
	s.dropPrivateSignInLocked()
	done := s.done
	s.mu.Unlock()
	<-done
	<-s.pollDone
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
		// The runner is replaced on each Soloist settings change, so it starts at the volume
		// saved by then.
		InitialVolume: so.Volume,
		OnVolume:      s.keepVolume,
	}
}

// keepVolume saves a launched Soloist's volume in the settings, for its next launch. It
// doesn't replace the runner, as other Soloist settings changes do.
func (s *Service) keepVolume(vol int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v := s.settings.Soloist.Volume; s.settings.Soloist.Mode != soloist.ModeLaunch || v != nil && *v == vol {
		return
	}
	next := s.settings
	next.Soloist.Volume = &vol
	if err := next.Save(s.opts.SettingsPath, s.opts.SecretsKey); err != nil {
		log.Warn().Err(err).Msg("spotify: save the Soloist volume")
		return
	}
	s.settings = next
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

// stateView is GET /desktop/spotify/state. Player is nil when nothing plays on the account, or
// no account is connected. Devices is nil while a connected account's list hasn't been
// fetched yet.
type stateView struct {
	Soloist soloist.Status `json:"soloist"`
	Account accountState   `json:"account"`
	Player  *Player        `json:"player"`
	Devices []Device       `json:"devices"`
}

// accountState says whether a client ID is set and an account connected, never the token.
type accountState struct {
	Configured bool `json:"configured"`
	Connected  bool `json:"connected"`
	// User is the account's name, once fetched.
	User string `json:"user"`
	// ID is the account's Spotify id, which the page compares with a playlist's owner.
	ID string `json:"id"`
	// Error says why the last poll of the Web API failed.
	Error string `json:"error"`
	// RedirectURI is what the user registers in their Spotify developer app.
	RedirectURI string `json:"redirectUri"`
	// Reconnect says the sign-in lacks a scope the app now asks for, so it needs a new one.
	Reconnect bool `json:"reconnect"`
}

// serveState answers the state, and keeps the poller polling the Web API: for the page, or with
// ?mode=background for the player bar on other pages, which needs less. Any other mode is the
// page's.
func (s *Service) serveState(w http.ResponseWriter, r *http.Request) {
	s.poll.touch(r.URL.Query().Get("mode") == "background")
	s.mu.Lock()
	a := s.settings.Account
	gen := s.accountGen
	runner := s.runner
	s.mu.Unlock()
	st := runner.Status()
	v := stateView{
		Soloist: st,
		Account: accountState{
			Configured:  a.ClientID != "",
			Connected:   a.Token != nil,
			RedirectURI: s.redirectURI(),
			Reconnect:   a.Token != nil && !hasScopes(a.Scopes),
		},
		Devices: []Device{},
	}
	if a.Token != nil {
		s.poll.expectDevice(reportedName(st))
		d := s.poll.snapshot(gen)
		v.Player, v.Account.Error = d.player, d.err()
		if d.user != nil {
			v.Account.User, v.Account.ID = d.user.Name, d.user.ID
		}
		if !d.devicesFetched {
			// Not fetched yet: null, so the page waits rather than saying there are none.
			v.Devices = nil
		}
		name := reportedName(st)
		for _, dev := range d.devices {
			dev.Soloist = name != "" && dev.Name == name
			v.Devices = append(v.Devices, dev)
		}
		s.nameDevices(&v)
	}
	nameLocal(&v, s.opts.DefaultDeviceName)
	writeJSON(w, http.StatusOK, v)
}

// nameResolver gives an id-like device name the name its receiver goes by, once known
// (connectname.Resolver).
type nameResolver interface {
	Name(name string) string
}

// nameDevices replaces the id-like names in v with the names the resolver found. It runs after
// the Soloist check, which compares Spotify's own names. v.Player is the poller's, so a renamed
// player is a copy.
func (s *Service) nameDevices(v *stateView) {
	for i := range v.Devices {
		if connectname.IDLike(v.Devices[i].Name) {
			v.Devices[i].Name = s.names.Name(v.Devices[i].Name)
		}
	}
	if v.Player == nil || v.Player.Device == nil || !connectname.IDLike(v.Player.Device.Name) {
		return
	}
	if n := s.names.Name(v.Player.Device.Name); n != v.Player.Device.Name {
		p := *v.Player
		dev := *p.Device
		dev.Name = n
		p.Device = &dev
		v.Player = &p
	}
}

// localName is what the page calls the Soloist this app runs, as it calls Brassy's own player.
const localName = "This computer"

// nameLocal gives a launched Soloist under its default name localName, wherever the page shows it
// as a device; a name the user chose stays. v.Soloist.DeviceName keeps the name to pick in the
// Spotify app. Like nameDevices, it leaves the poller's player alone.
func nameLocal(v *stateView, defaultName string) {
	if v.Soloist.Mode != soloist.ModeLaunch || defaultName == "" || reportedName(v.Soloist) != defaultName {
		return
	}
	snap := *v.Soloist.Snapshot
	snap.DeviceName = localName
	v.Soloist.Snapshot = &snap
	for i := range v.Devices {
		if v.Devices[i].Soloist {
			v.Devices[i].Name = localName
		}
	}
	if v.Player != nil && v.Player.Device != nil && v.Player.Device.Name == defaultName {
		p := *v.Player
		dev := *p.Device
		dev.Name = localName
		p.Device = &dev
		v.Player = &p
	}
}

// reportedName is the device name a connected Soloist reported, or "". The configured name
// isn't used: the Spotify app on this Mac may carry it too.
func reportedName(st soloist.Status) string {
	if st.Snapshot == nil {
		return ""
	}
	return st.Snapshot.DeviceName
}

// remote returns the Web API for the current sign-in and its generation, or ErrDisconnected.
func (s *Service) remote() (remote, uint64, error) {
	api, gen, err := s.webAPI()
	if err != nil {
		return nil, gen, err
	}
	return api, gen, nil
}

func (s *Service) webAPI() (*webAPI, uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.webAPILocked()
}

func (s *Service) webAPILocked() (*webAPI, uint64, error) {
	ts, err := s.tokenSourceLocked()
	if err != nil {
		return nil, s.accountGen, err
	}
	return &webAPI{
		base:   s.apiBase,
		client: oauth2.NewClient(s.ctx, ts),
		drop:   func() { s.dropToken(ts.gen) },
	}, ts.gen, nil
}

// runCall runs f against the Web API for the current sign-in gen, within timeout, and reports
// whether f succeeded; otherwise it has answered, as runWebAPI says, with failed as the 502's
// message unless f returns a failedError. While Spotify asks to wait, it doesn't run f.
func (s *Service) runCall(
	w http.ResponseWriter,
	r *http.Request,
	timeout time.Duration,
	failed string,
	f func(ctx context.Context, a *webAPI, gen uint64) error,
) bool {
	if d := s.poll.heldFor(); d > 0 {
		tooMany(w, d)
		return false
	}
	api, gen, err := s.webAPI()
	if err == nil {
		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()
		err = f(ctx, api, gen)
	}
	if err != nil {
		if fe, ok := errors.AsType[failedError](err); ok {
			failed = fe.failed
		}
		s.webAPIError(w, r, err, failed)
		return false
	}
	return true
}

// failedError is a Web API error with its own 502 message, for a later call of one request.
type failedError struct {
	error
	failed string
}

func (e failedError) Unwrap() error { return e.error }

// webAPIError answers a failed Web API call as runWebAPI says; failed is the 502's message.
func (s *Service) webAPIError(w http.ResponseWriter, r *http.Request, err error, failed string) {
	var rl *RateLimitError
	var pe *PlayerError
	switch {
	case errors.Is(err, ErrDisconnected):
		http.Error(w, "not connected", http.StatusConflict)
	case errors.Is(err, ErrForbidden):
		http.Error(w, "Premium or allowlisting needed", http.StatusForbidden)
	case errors.As(err, &rl):
		s.poll.holdOff(rl.RetryAfter)
		tooMany(w, rl.RetryAfter)
	case errors.As(err, &pe):
		http.Error(w, pe.Error(), http.StatusConflict)
	default:
		log.Warn().Err(err).Str("path", r.URL.Path).Msg("spotify: Web API call")
		http.Error(w, failed, http.StatusBadGateway)
	}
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

// tooMany answers 429 with Retry-After in whole seconds, rounded up.
func tooMany(w http.ResponseWriter, d time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(int((d+time.Second-1)/time.Second)))
	http.Error(w, "Spotify asked to wait", http.StatusTooManyRequests)
}

// decodeJSON decodes a JSON body into v, or answers the error and returns false.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	return decodeJSONUpTo(w, r, v, maxBody)
}

// decodeJSONUpTo is decodeJSON for a body of at most limit bytes.
func decodeJSONUpTo(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	if !requireJSON(w, r) {
		return false
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit)).Decode(v); err != nil {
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
