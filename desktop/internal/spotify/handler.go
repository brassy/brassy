package spotify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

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

// playerRequest is the body of POST /desktop/spotify/player/{action}: the argument the action
// takes, if any.
type playerRequest struct {
	PositionMS *int64 `json:"positionMs"`
	Volume     *int   `json:"volume"`
	Enabled    *bool  `json:"enabled"`
	Mode       string `json:"mode"`
	// ContextURI and OffsetURI make play start OffsetURI inside the context ContextURI; a
	// ContextURI alone plays the context from its start.
	ContextURI string `json:"contextUri"`
	OffsetURI  string `json:"offsetUri"`
	// TrackURI makes play start that track with no context: alone, or followed by NextURIs.
	TrackURI string   `json:"trackUri"`
	NextURIs []string `json:"nextUris"`
	// DeviceID makes a play of a context or a track start on that Spotify Connect device, even
	// when the account has no playback session. A plain play can't take it.
	DeviceID string `json:"deviceId"`
}

// maxNextURIs caps the tracks a play lists after its first.
const maxNextURIs = 99

func notTrackURI(uri string) bool {
	id, ok := strings.CutPrefix(uri, "spotify:track:")
	return !ok || id == ""
}

// play validates the play action's arguments and returns its Web API call.
func (req playerRequest) play() (func(context.Context, *webAPI) error, error) {
	var positionMS int64
	if req.PositionMS != nil {
		if *req.PositionMS < 0 {
			return nil, errors.New("play needs positionMs of 0 or more")
		}
		positionMS = *req.PositionMS
	}
	if len(req.NextURIs) > 0 && req.TrackURI == "" {
		return nil, errors.New("nextUris needs trackUri")
	}
	if req.TrackURI != "" {
		if req.ContextURI != "" || req.OffsetURI != "" {
			return nil, errors.New("play of a track takes neither contextUri nor offsetUri")
		}
		uris := append([]string{req.TrackURI}, req.NextURIs...)
		if len(req.NextURIs) > maxNextURIs || slices.ContainsFunc(uris, notTrackURI) {
			return nil, errors.New("play of a track needs trackUri, and at most 99 nextUris, all spotify:track: URIs")
		}
		deviceID := strings.TrimSpace(req.DeviceID)
		return func(ctx context.Context, a *webAPI) error { return a.PlayTracks(ctx, uris, deviceID, positionMS) }, nil
	}
	if req.ContextURI == "" && req.OffsetURI == "" {
		if req.PositionMS != nil {
			return nil, errors.New("play from a position needs contextUri or trackUri")
		}
		if strings.TrimSpace(req.DeviceID) != "" {
			return nil, errors.New("play on a device needs contextUri or trackUri")
		}
		return func(ctx context.Context, a *webAPI) error { return a.Play(ctx) }, nil
	}
	if !strings.HasPrefix(req.ContextURI, "spotify:") || len(req.ContextURI) == len("spotify:") {
		return nil, errors.New("play in a context needs contextUri, a spotify: URI")
	}
	if req.OffsetURI != "" && !strings.HasPrefix(req.OffsetURI, "spotify:track:") &&
		!strings.HasPrefix(req.OffsetURI, "spotify:episode:") {
		return nil, errors.New("play in a context needs offsetUri, a spotify:track: or spotify:episode: URI")
	}
	contextURI, offsetURI, deviceID := req.ContextURI, req.OffsetURI, strings.TrimSpace(req.DeviceID)
	return func(ctx context.Context, a *webAPI) error {
		return a.PlayContext(ctx, contextURI, offsetURI, deviceID, positionMS)
	}, nil
}

// action returns the Web API call for an action and its argument, refusing unknown actions and
// missing or out-of-range arguments.
func (req playerRequest) action(name string) (func(context.Context, *webAPI) error, error) {
	switch name {
	case "play":
		return req.play()
	case "pause":
		return func(ctx context.Context, a *webAPI) error { return a.Pause(ctx) }, nil
	case "next":
		return func(ctx context.Context, a *webAPI) error { return a.Next(ctx) }, nil
	case "previous":
		return func(ctx context.Context, a *webAPI) error { return a.Previous(ctx) }, nil
	case "seek":
		if req.PositionMS == nil || *req.PositionMS < 0 {
			return nil, errors.New("seek needs positionMs of 0 or more")
		}
		ms := *req.PositionMS
		return func(ctx context.Context, a *webAPI) error { return a.Seek(ctx, ms) }, nil
	case "volume":
		if req.Volume == nil || *req.Volume < 0 || *req.Volume > 100 {
			return nil, errors.New("volume needs volume from 0 to 100")
		}
		pct := *req.Volume
		return func(ctx context.Context, a *webAPI) error { return a.Volume(ctx, pct) }, nil
	case "shuffle":
		if req.Enabled == nil {
			return nil, errors.New("shuffle needs enabled")
		}
		on := *req.Enabled
		return func(ctx context.Context, a *webAPI) error { return a.Shuffle(ctx, on) }, nil
	case "repeat":
		switch req.Mode {
		case "off", "context", "track":
		default:
			return nil, errors.New("repeat needs mode off, context or track")
		}
		mode := req.Mode
		return func(ctx context.Context, a *webAPI) error { return a.Repeat(ctx, mode) }, nil
	}
	return nil, fmt.Errorf("unknown action %q", name)
}

func (s *Service) servePlayer(w http.ResponseWriter, r *http.Request) {
	var req playerRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	f, err := req.action(r.PathValue("action"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	// A play on a device waits for the playback to show there, as a transfer does. Only play
	// takes a deviceId; the other actions ignore it, so they set no target.
	target := ""
	if r.PathValue("action") == "play" {
		target = strings.TrimSpace(req.DeviceID)
	}
	s.runWebAPI(w, r, target, f)
}

// transferRequest is the body of POST /desktop/spotify/transfer.
type transferRequest struct {
	DeviceID string `json:"deviceId"`
	Play     bool   `json:"play"`
}

func (s *Service) serveTransfer(w http.ResponseWriter, r *http.Request) {
	var req transferRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	id := strings.TrimSpace(req.DeviceID)
	if id == "" {
		http.Error(w, "transfer needs deviceId", http.StatusBadRequest)
		return
	}
	s.runWebAPI(w, r, id, func(ctx context.Context, a *webAPI) error { return a.Transfer(ctx, id, req.Play) })
}

// runWebAPI sends a command to the Web API and answers 204, then has the poller fetch the
// playback it changed; target is the device a transfer moves it to, or "". Errors answer 409
// (no account, or the playback refused it), 403 (Premium or allowlisting needed), 429 with
// Retry-After, or 502. While Spotify asks to wait, it answers 429 without calling it.
func (s *Service) runWebAPI(
	w http.ResponseWriter,
	r *http.Request,
	target string,
	f func(context.Context, *webAPI) error,
) {
	if d := s.poll.heldFor(); d > 0 {
		tooMany(w, d)
		return
	}
	before := s.poll.current()
	api, _, err := s.webAPI()
	if err == nil {
		ctx, cancel := context.WithTimeout(r.Context(), commandTimeout)
		defer cancel()
		err = f(ctx, api)
	}
	if err != nil {
		s.webAPIError(w, r, err, "Spotify didn't take the command")
		return
	}
	s.poll.refresh(before, target)
	w.WriteHeader(http.StatusNoContent)
}

// queueView is GET /desktop/spotify/queue.
type queueView struct {
	Tracks []Track `json:"tracks"`
}

// serveQueue answers what is queued after the track playing on the account, fetched from the
// Web API on each request, with runWebAPI's errors.
func (s *Service) serveQueue(w http.ResponseWriter, r *http.Request) {
	if d := s.poll.heldFor(); d > 0 {
		tooMany(w, d)
		return
	}
	api, _, err := s.webAPI()
	var tracks []Track
	if err == nil {
		ctx, cancel := context.WithTimeout(r.Context(), commandTimeout)
		defer cancel()
		tracks, err = api.Queue(ctx)
	}
	if err != nil {
		s.webAPIError(w, r, err, "Spotify didn't send the queue")
		return
	}
	writeJSON(w, http.StatusOK, queueView{Tracks: tracks})
}

// contextRef is a context URI the Web API can list: its type and its id, which is the user's for
// the collection.
type contextRef struct {
	kind, id string
}

// name is how a failure message names the list: the page shows that message as it is.
func (c contextRef) name() string {
	if c.kind == "collection" {
		return "Liked Songs"
	}
	return "the " + c.kind
}

// key is the URI a card and a repeat are told by: a playlist's legacy URI becomes the canonical one.
func (c contextRef) key(uri string) string {
	if c.kind == "playlist" {
		return "spotify:playlist:" + c.id
	}
	return uri
}

// scopes are the ones listing the context needs: an album or an artist needs none.
func (c contextRef) scopes() []string {
	switch c.kind {
	case "playlist":
		return []string{"playlist-read-private", "playlist-read-collaborative"}
	case "collection":
		return []string{"user-library-read"}
	}
	return nil
}

// parseContextURI reads spotify:album:<id>, spotify:playlist:<id>, spotify:artist:<id>, spotify:show:<id>, the legacy
// spotify:user:<id>:playlist:<id> and Liked Songs as spotify:user:<id>:collection; ids are base62.
func parseContextURI(uri string) (contextRef, bool) {
	parts := strings.Split(uri, ":")
	if len(parts) < 2 || parts[0] != "spotify" {
		return contextRef{}, false
	}
	switch {
	case len(parts) == 3 && (parts[1] == "album" || parts[1] == "playlist" || parts[1] == "artist" || parts[1] == "show") && base62(parts[2]):
		return contextRef{parts[1], parts[2]}, true
	case len(parts) == 5 && parts[1] == "user" && parts[2] != "" && parts[3] == "playlist" && base62(parts[4]):
		return contextRef{"playlist", parts[4]}, true
	case len(parts) == 4 && parts[1] == "user" && parts[2] != "" && parts[3] == "collection":
		return contextRef{kind: "collection"}, true
	}
	return contextRef{}, false
}

func base62(id string) bool {
	return id != "" && !strings.ContainsFunc(id, func(r rune) bool {
		return (r < '0' || r > '9') && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z')
	})
}

// serveContext answers the album, playlist, artist, show or Liked Songs ?uri= names, with up to
// maxContextTracks of its tracks, fetched from the Web API on each request and never by the
// poller, with runWebAPI's errors and 400 for a URI it can't list. Tracks Spotify refuses are
// unavailable as "reconnect" while the sign-in lacks a scope, else as "restricted", unless the
// private API lists the playlist.
func (s *Service) serveContext(w http.ResponseWriter, r *http.Request) {
	uri := r.URL.Query().Get("uri")
	ref, ok := parseContextURI(uri)
	if !ok {
		http.Error(w, "uri must name an album, a playlist, an artist, a show or Liked Songs", http.StatusBadRequest)
		return
	}
	if d := s.poll.heldFor(); d > 0 {
		tooMany(w, d)
		return
	}
	s.mu.Lock()
	reconnect := !hasAllOf(s.settings.Account.Scopes, ref.scopes()...)
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), contextTimeout)
	defer cancel()
	api, gen, err := s.webAPI()
	var pc *PlayingContext
	if err == nil {
		switch ref.kind {
		case "album":
			pc, err = api.Album(ctx, ref.id)
		case "playlist":
			pc, err = api.Playlist(ctx, ref.id)
		case "artist":
			pc, err = api.Artist(ctx, ref.id)
		case "show":
			pc, err = api.Show(ctx, ref.id)
		case "collection":
			pc, err = api.SavedTracks(ctx)
		}
	}
	if err != nil {
		s.webAPIError(w, r, err, "Spotify didn't send "+ref.name())
		return
	}
	if ref.kind == "collection" {
		pc.URI = uri
		if pc.Owner, err = s.userName(ctx, api, gen); err != nil {
			s.webAPIError(w, r, err, "Spotify didn't send the account's name")
			return
		}
	}
	if pc.Unavailable == UnavailableRestricted && reconnect {
		pc.Unavailable = UnavailableReconnect
	}
	if ref.kind == "playlist" && pc.Unavailable == UnavailableRestricted {
		s.fillPrivatePlaylist(ctx, pc)
	}
	writeJSON(w, http.StatusOK, pc)
}

// maxSearchQuery caps a search term, in bytes; maxSearchOffset is the largest offset Spotify takes.
const (
	maxSearchQuery  = 200
	maxSearchOffset = 1000
)

// searchTypes are the types ?type= may list, in the order Spotify is asked.
var searchTypes = []string{"track", "album", "artist"}

// parseSearchTypes reads a comma list of searchTypes, all of them when empty. It reports false for
// another type or a repeat.
func parseSearchTypes(list string) ([]string, bool) {
	if list == "" {
		return searchTypes, true
	}
	var out []string
	for _, t := range searchTypes {
		if slices.Contains(strings.Split(list, ","), t) {
			out = append(out, t)
		}
	}
	return out, len(out) == len(strings.Split(list, ","))
}

// serveSearch answers ?q= with a page of ?type= (a comma list of track, album and artist; all by
// default) results from ?offset= (0 to 1000), fetched from the Web API on each request, with
// runWebAPI's errors and 400 for an empty or over-long term, another type or a bad offset.
func (s *Service) serveSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	term := strings.TrimSpace(q.Get("q"))
	if term == "" || len(term) > maxSearchQuery {
		http.Error(w, "q must be 1 to 200 bytes", http.StatusBadRequest)
		return
	}
	types, ok := parseSearchTypes(q.Get("type"))
	if !ok {
		http.Error(w, "type must list track, album or artist", http.StatusBadRequest)
		return
	}
	offset := 0
	if v := q.Get("offset"); v != "" {
		var err error
		if offset, err = strconv.Atoi(v); err != nil || offset < 0 || offset > maxSearchOffset {
			http.Error(w, "offset must be 0 to 1000", http.StatusBadRequest)
			return
		}
	}
	if d := s.poll.heldFor(); d > 0 {
		tooMany(w, d)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), contextTimeout)
	defer cancel()
	api, _, err := s.webAPI()
	var res *SearchResult
	if err == nil {
		res, err = api.Search(ctx, term, types, offset)
	}
	if err != nil {
		s.webAPIError(w, r, err, "Spotify didn't send the search results")
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// serveTrack answers the track ?id= (base62) as the Web API describes it, so that a track the
// Soloist reports by name gains the URIs of its artists and album. Errors are runWebAPI's, and 400
// is for a bad id.
func (s *Service) serveTrack(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if !base62(id) {
		http.Error(w, "id must be a Spotify id", http.StatusBadRequest)
		return
	}
	if d := s.poll.heldFor(); d > 0 {
		tooMany(w, d)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), contextTimeout)
	defer cancel()
	api, _, err := s.webAPI()
	var res *Track
	if err == nil {
		res, err = api.Track(ctx, id)
	}
	if err != nil {
		s.webAPIError(w, r, err, "Spotify didn't send the track")
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// serveArtistAlbums answers the page of the releases of the artist ?id= (base62) in ?group= (album,
// single, compilation or appears_on; albums and singles when missing) from ?offset= (0 to 1000),
// fetched from the Web API on each request, with runWebAPI's errors and 400 for a bad id, group or
// offset.
func (s *Service) serveArtistAlbums(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	id := q.Get("id")
	if !base62(id) {
		http.Error(w, "id must be a Spotify id", http.StatusBadRequest)
		return
	}
	group := q.Get("group")
	if group != "" && !slices.Contains([]string{"album", "single", "compilation", "appears_on"}, group) {
		http.Error(w, "group must be album, single, compilation or appears_on", http.StatusBadRequest)
		return
	}
	offset := 0
	if v := q.Get("offset"); v != "" {
		var err error
		if offset, err = strconv.Atoi(v); err != nil || offset < 0 || offset > maxSearchOffset {
			http.Error(w, "offset must be 0 to 1000", http.StatusBadRequest)
			return
		}
	}
	if d := s.poll.heldFor(); d > 0 {
		tooMany(w, d)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), contextTimeout)
	defer cancel()
	api, _, err := s.webAPI()
	var res *Page[AlbumSummary]
	if err == nil {
		res, err = api.ArtistAlbums(ctx, id, group, offset)
	}
	if err != nil {
		s.webAPIError(w, r, err, "Spotify didn't send the artist's albums")
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// homeOffset reads ?offset= (0 to 1000), writing 400 and returning false when it is bad.
func homeOffset(w http.ResponseWriter, r *http.Request) (int, bool) {
	v := r.URL.Query().Get("offset")
	if v == "" {
		return 0, true
	}
	offset, err := strconv.Atoi(v)
	if err != nil || offset < 0 || offset > maxSearchOffset {
		http.Error(w, "offset must be 0 to 1000", http.StatusBadRequest)
		return 0, false
	}
	return offset, true
}

// serveHomePage answers with what fetch gets from the Web API for a section of the home view,
// passed through wrap, with runWebAPI's errors. A section Spotify refuses with a 403 or 404
// answers an empty page, so that the others still show.
func serveHomePage[T any](s *Service, w http.ResponseWriter, r *http.Request, failed string, offset int,
	fetch func(context.Context, *webAPI, uint64) (*Page[T], error), wrap func(*Page[T]) any,
) {
	if d := s.poll.heldFor(); d > 0 {
		tooMany(w, d)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), contextTimeout)
	defer cancel()
	api, gen, err := s.webAPI()
	var res *Page[T]
	if err == nil {
		res, err = fetch(ctx, api, gen)
		if refused(err) {
			res, err = &Page[T]{Items: []T{}, Next: offset}, nil
		}
	}
	if err != nil {
		s.webAPIError(w, r, err, failed)
		return
	}
	writeJSON(w, http.StatusOK, wrap(res))
}

func plainPage[T any](p *Page[T]) any { return p }

// servePlaylists answers the page of the account's playlists from ?offset= (0 to 1000), 20 at a
// time, fetched on each request, with serveHomePage's answers and 400 for a bad offset.
func (s *Service) servePlaylists(w http.ResponseWriter, r *http.Request) {
	offset, ok := homeOffset(w, r)
	if !ok {
		return
	}
	serveHomePage(s, w, r, "Spotify didn't send your playlists", offset,
		func(ctx context.Context, api *webAPI, gen uint64) (*Page[PlaylistSummary], error) {
			u, err := s.user(ctx, api, gen)
			if err != nil {
				return nil, err
			}
			return api.Playlists(ctx, u.ID, offset)
		},
		plainPage)
}

// serveSavedAlbums answers the page of the albums the account saved, as servePlaylists does.
func (s *Service) serveSavedAlbums(w http.ResponseWriter, r *http.Request) {
	offset, ok := homeOffset(w, r)
	if !ok {
		return
	}
	serveHomePage(s, w, r, "Spotify didn't send your saved albums", offset,
		func(ctx context.Context, api *webAPI, _ uint64) (*Page[AlbumSummary], error) {
			return api.SavedAlbums(ctx, offset)
		},
		plainPage)
}

// serveSavedShows answers the page of the shows the account saved, as servePlaylists does.
func (s *Service) serveSavedShows(w http.ResponseWriter, r *http.Request) {
	offset, ok := homeOffset(w, r)
	if !ok {
		return
	}
	serveHomePage(s, w, r, "Spotify didn't send your saved shows", offset,
		func(ctx context.Context, api *webAPI, _ uint64) (*Page[ShowSummary], error) {
			return api.SavedShows(ctx, offset)
		},
		plainPage)
}

// topArtistsView is GET /desktop/spotify/top-artists. Unavailable is "reconnect", with an empty
// page, while the sign-in lacks a scope.
type topArtistsView struct {
	Unavailable string               `json:"unavailable"`
	Page        *Page[ArtistSummary] `json:"page"`
}

// serveTopArtists answers the account's 20 most played artists of the last six months, fetched on
// each request, with serveHomePage's answers.
func (s *Service) serveTopArtists(w http.ResponseWriter, r *http.Request) {
	if _, _, err := s.webAPI(); err != nil {
		s.webAPIError(w, r, err, "Spotify didn't send your top artists")
		return
	}
	s.mu.Lock()
	reconnect := !hasAllOf(s.settings.Account.Scopes, "user-top-read")
	s.mu.Unlock()
	if reconnect {
		writeJSON(
			w,
			http.StatusOK,
			topArtistsView{Unavailable: UnavailableReconnect, Page: &Page[ArtistSummary]{Items: []ArtistSummary{}}},
		)
		return
	}
	serveHomePage(s, w, r, "Spotify didn't send your top artists", 0,
		func(ctx context.Context, api *webAPI, _ uint64) (*Page[ArtistSummary], error) {
			return api.TopArtists(ctx)
		},
		func(p *Page[ArtistSummary]) any { return topArtistsView{Page: p} })
}

// followedArtistsView is GET /desktop/spotify/followed-artists. Unavailable is "reconnect", with
// an empty page, while the sign-in lacks a scope.
type followedArtistsView struct {
	Unavailable string                     `json:"unavailable"`
	Page        *CursorPage[ArtistSummary] `json:"page"`
}

// serveFollowedArtists answers the page of the artists the account follows after the artist id
// ?after= (base62, none for the first page), 20 at a time, fetched on each request, with
// serveHomePage's answers and 400 for a bad cursor.
func (s *Service) serveFollowedArtists(w http.ResponseWriter, r *http.Request) {
	after := r.URL.Query().Get("after")
	if after != "" && !base62(after) {
		http.Error(w, "after must be an artist id", http.StatusBadRequest)
		return
	}
	const failed = "Spotify didn't send the artists you follow"
	if _, _, err := s.webAPI(); err != nil {
		s.webAPIError(w, r, err, failed)
		return
	}
	s.mu.Lock()
	reconnect := !hasAllOf(s.settings.Account.Scopes, "user-follow-read")
	s.mu.Unlock()
	empty := &CursorPage[ArtistSummary]{Items: []ArtistSummary{}}
	if reconnect {
		writeJSON(w, http.StatusOK, followedArtistsView{Unavailable: UnavailableReconnect, Page: empty})
		return
	}
	if d := s.poll.heldFor(); d > 0 {
		tooMany(w, d)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), contextTimeout)
	defer cancel()
	api, _, err := s.webAPI()
	var page *CursorPage[ArtistSummary]
	if err == nil {
		page, err = api.FollowedArtists(ctx, after)
		if refused(err) {
			page, err = empty, nil
		}
	}
	if err != nil {
		s.webAPIError(w, r, err, failed)
		return
	}
	writeJSON(w, http.StatusOK, followedArtistsView{Page: page})
}

// recentView is GET /desktop/spotify/recent. Unavailable is "reconnect", with no entries, while
// the sign-in lacks a scope.
//
// Before is the unix-ms time to send as ?before= for the next older entries, empty when Spotify
// has no older plays.
type recentView struct {
	Unavailable string        `json:"unavailable"`
	Entries     []recentEntry `json:"entries"`
	Before      string        `json:"before,omitempty"`
}

// recentEntry is the track last played from a context. Context is nil only for the first entry,
// a track played from no context the page can list.
type recentEntry struct {
	Track    Track          `json:"track"`
	PlayedAt string         `json:"playedAt"`
	Context  *recentContext `json:"context"`
}

// recentContext names a context of what played last for the page. Name and CoverURL are empty
// when Spotify didn't give them. Artists and ArtistURIs are an album's own, which can differ from
// the played track's guests.
type recentContext struct {
	URI        string   `json:"uri"`
	Type       string   `json:"type"`
	Name       string   `json:"name"`
	CoverURL   string   `json:"coverUrl"`
	URL        string   `json:"url"`
	Artists    []string `json:"artists,omitempty"`
	ArtistURIs []string `json:"artistUris,omitempty"`
}

// serveRecent answers what played last on the account: the last track, then the last track of
// each other album, playlist, artist or Liked Songs played, up to maxRecent entries, fetched from
// the Web API on each request and never by the poller, with runWebAPI's errors. Each playlist
// costs a call for its name and cover, unless an earlier request looked it up. ?before= (a unix-ms
// time, 400 otherwise) lists the plays before it, and the answer's before is the time to ask for
// the plays older than those it read.
func (s *Service) serveRecent(w http.ResponseWriter, r *http.Request) {
	before := r.URL.Query().Get("before")
	if n, err := strconv.ParseInt(before, 10, 64); before != "" && (err != nil || n <= 0) {
		http.Error(w, "before must be a unix time in milliseconds", http.StatusBadRequest)
		return
	}
	api, gen, err := s.webAPI()
	if err != nil {
		s.webAPIError(w, r, err, "Spotify didn't send what played last")
		return
	}
	s.mu.Lock()
	reconnect := !hasAllOf(s.settings.Account.Scopes, "user-read-recently-played")
	s.mu.Unlock()
	if reconnect {
		writeJSON(w, http.StatusOK, recentView{Unavailable: UnavailableReconnect, Entries: []recentEntry{}})
		return
	}
	if d := s.poll.heldFor(); d > 0 {
		tooMany(w, d)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), contextTimeout)
	defer cancel()
	played, full, err := api.RecentlyPlayed(ctx, before)
	if err == nil {
		entries, read := recentEntries(played, before == "")
		if err = s.namePlaylists(ctx, api, gen, entries); err == nil {
			v := recentView{Entries: entries}
			if read > 0 && (full || read < len(played)) {
				v.Before = playedBefore(played[read-1].PlayedAt)
			}
			writeJSON(w, http.StatusOK, v)
			return
		}
	}
	s.webAPIError(w, r, err, "Spotify didn't send what played last")
}

// playedBefore is the ?before= that lists the plays older than the one played at playedAt, empty
// when Spotify's time can't be read.
func playedBefore(playedAt string) string {
	t, err := time.Parse(time.RFC3339Nano, playedAt)
	if err != nil {
		return ""
	}
	return strconv.FormatInt(t.UnixMilli(), 10)
}

// recentEntries keeps the newest track of each context the page can list, up to maxRecent, and
// the newest track played when it came from no such context, if newest says played starts at the
// newest play. Playlists are left unnamed. read is how many of played it went through: all,
// unless the entries filled up first.
func recentEntries(played []Played, newest bool) (entries []recentEntry, read int) {
	out := []recentEntry{}
	seen := map[string]bool{}
	for i, p := range played {
		var ref contextRef
		ok := false
		if p.Context != nil {
			ref, ok = parseContextURI(p.Context.URI)
			// The page lists no show among what played last, as before shows had a context.
			ok = ok && ref.kind != "show"
		}
		switch {
		case !ok && i == 0 && newest:
			out = append(out, recentEntry{Track: p.Track, PlayedAt: p.PlayedAt})
		case !ok || seen[ref.key(p.Context.URI)]:
			continue
		default:
			seen[ref.key(p.Context.URI)] = true
			out = append(out, recentEntry{Track: p.Track, PlayedAt: p.PlayedAt, Context: p.namedContext(ref)})
		}
		if len(out) == maxRecent {
			return out, i + 1
		}
	}
	return out, len(played)
}

// namedContext names the context ref of p from what the track says: its album, the artist the
// context is, or Liked Songs. A playlist gets only its link.
func (p Played) namedContext(ref contextRef) *recentContext {
	c := &recentContext{URI: ref.key(p.Context.URI), Type: ref.kind}
	switch ref.kind {
	case "collection":
		c.Name, c.URL = "Liked Songs", likedSongsURL
		return c
	case "album":
		if al := p.album; al != nil {
			c.Name, c.CoverURL = al.name, al.coverURL
			for _, ar := range al.artists {
				c.Artists, c.ArtistURIs = append(c.Artists, ar.name), append(c.ArtistURIs, ar.uri)
			}
			if al.uri == c.URI {
				c.URL = al.url
			}
		}
	case "artist":
		for _, ar := range p.artists {
			if ar.uri == c.URI {
				c.Name = ar.name
				break
			}
		}
		if c.Name == "" && len(p.artists) > 0 {
			c.Name = p.artists[0].name
		}
		if p.album != nil {
			c.CoverURL = p.album.coverURL
		}
	}
	if c.URL == "" {
		c.URL = "https://open.spotify.com/" + ref.kind + "/" + ref.id
	}
	return c
}

// namePlaylists fills the name and cover of each playlist in entries, from the headers kept for
// the sign-in gen or with one call each, kept for the next request. A playlist Spotify refuses
// stays unnamed for the sign-in, one it fails to send for this request; a 429 holds off the Web
// API and leaves the rest unnamed. It
// returns ErrDisconnected when the sign-in went away meanwhile.
func (s *Service) namePlaylists(ctx context.Context, api *webAPI, gen uint64, entries []recentEntry) error {
	held := false
	for _, e := range entries {
		c := e.Context
		if c == nil || c.Type != "playlist" {
			continue
		}
		h, ok := s.playlistHeader(gen, c.URI)
		if !ok {
			if held || ctx.Err() != nil {
				continue
			}
			var err error
			h, err = api.PlaylistHeader(ctx, strings.TrimPrefix(c.URI, "spotify:playlist:"))
			var rl *RateLimitError
			switch {
			case err == nil:
				s.keepPlaylistHeader(gen, c.URI, h)
			case errors.Is(err, ErrDisconnected):
				return err
			case errors.As(err, &rl):
				s.poll.holdOff(rl.RetryAfter)
				held = true
				continue
			case refused(err):
				// Kept unnamed, so a playlist Spotify won't show this sign-in costs one call.
				s.keepPlaylistHeader(gen, c.URI, PlaylistHeader{})
				continue
			default:
				log.Warn().Err(err).Msg("spotify: playlist header")
				continue
			}
		}
		c.Name, c.CoverURL = h.Name, h.CoverURL
		if h.URL != "" {
			c.URL = h.URL
		}
	}
	return nil
}

// playlistHeader is the header kept for the playlist uri under the sign-in gen.
func (s *Service) playlistHeader(gen uint64, uri string) (PlaylistHeader, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.playlistsGen != gen {
		return PlaylistHeader{}, false
	}
	h, ok := s.playlists[uri]
	return h, ok
}

// keepPlaylistHeader keeps a playlist's header for the sign-in gen, dropping those of an earlier
// sign-in, and an arbitrary one once maxPlaylistHeaders are kept. A header from a request of an
// earlier sign-in is dropped.
func (s *Service) keepPlaylistHeader(gen uint64, uri string, h PlaylistHeader) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.playlists != nil && gen < s.playlistsGen {
		return
	}
	if s.playlists == nil || s.playlistsGen != gen {
		s.playlists, s.playlistsGen = map[string]PlaylistHeader{}, gen
	}
	if _, ok := s.playlists[uri]; !ok && len(s.playlists) >= maxPlaylistHeaders {
		for k := range s.playlists {
			delete(s.playlists, k)
			break
		}
	}
	s.playlists[uri] = h
}

// user is the account the poller fetched, or, before its first fetch of it, the account fetched now.
func (s *Service) user(ctx context.Context, api *webAPI, gen uint64) (*User, error) {
	if u := s.poll.snapshot(gen).user; u != nil {
		return u, nil
	}
	return api.Me(ctx)
}

// userName is the account's name, as user finds it.
func (s *Service) userName(ctx context.Context, api *webAPI, gen uint64) (string, error) {
	u, err := s.user(ctx, api, gen)
	if err != nil {
		return "", err
	}
	return u.Name, nil
}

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

// settingsView is GET /desktop/spotify/settings. It says whether a key is saved, never the key.
type settingsView struct {
	Soloist     soloistView `json:"soloist"`
	Account     accountView `json:"account"`
	PrivateHome bool        `json:"privateHome"`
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
	}, Account: accountView{ClientID: s.settings.Account.ClientID}, PrivateHome: s.settings.PrivateHome}
}

func (s *Service) serveSettings(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	v := s.viewLocked()
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, v)
}

// settingsUpdate is the body of PUT /desktop/spotify/settings: the GET shape, plus apiKey when it
// changes. An apiKey left out keeps the saved key; an empty one removes it. A section or
// privateHome left out keeps what is saved.
type settingsUpdate struct {
	Soloist     *soloistUpdate `json:"soloist"`
	Account     *accountView   `json:"account"`
	PrivateHome *bool          `json:"privateHome"`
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
	if req.Soloist == nil && req.Account == nil && req.PrivateHome == nil {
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
		if next.Soloist.APIKey != s.settings.Soloist.APIKey {
			next.secretsChanged()
		}
	}
	accountChanged := false
	if req.Account != nil {
		// A token is only good with the client ID it was issued to.
		if id := strings.TrimSpace(req.Account.ClientID); id != next.Account.ClientID {
			next.Account = AccountSettings{ClientID: id}
			next.secretsChanged()
			accountChanged = true
		}
	}
	if req.PrivateHome != nil {
		next.PrivateHome = *req.PrivateHome
	}
	if err := next.Save(s.opts.SettingsPath, s.opts.SecretsKey); err != nil {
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

// maxAPIKeyLen is the longest key Soloist's setup-api-key reads.
const maxAPIKeyLen = 4096

// soloistSettings makes the Soloist settings from an update. The default device name is kept
// unsaved, so it follows the default.
func (s *Service) soloistSettings(req soloistUpdate) (SoloistSettings, error) {
	next := SoloistSettings{
		Mode:       req.Mode,
		Path:       req.Path,
		APIKey:     s.settings.Soloist.APIKey,
		Volume:     s.settings.Soloist.Volume,
		DeviceName: req.DeviceName,
		Addr:       req.Addr,
	}
	if req.APIKey != nil {
		next.APIKey = strings.TrimSpace(*req.APIKey)
		// Soloist's setup-api-key takes one line without spaces.
		if len(next.APIKey) > maxAPIKeyLen || strings.ContainsFunc(next.APIKey, unicode.IsSpace) {
			return next, fmt.Errorf("the Soloist API key must have no spaces and at most %d characters", maxAPIKeyLen)
		}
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
