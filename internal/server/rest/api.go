// Package rest implements the JSON API and WebSocket event stream used by the web UI.
package rest

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog"

	"github.com/brassy/brassy/internal/config"
	"github.com/brassy/brassy/internal/events"
	"github.com/brassy/brassy/internal/library"
	"github.com/brassy/brassy/internal/listenbrainz"
	"github.com/brassy/brassy/internal/playback"
	"github.com/brassy/brassy/internal/scanner"
)

// Prefix is the mount point of the API.
const Prefix = "/api/v1"

// SystemInfo is returned by GET /system.
type SystemInfo struct {
	Version          string `json:"version"`
	Commit           string `json:"commit"`
	StartedAt        int64  `json:"startedAt"`
	UptimeSeconds    int64  `json:"uptimeSeconds"`
	FFmpeg           string `json:"ffmpeg,omitempty"`
	AdvertiseAddress string `json:"advertiseAddress"`
	ServerName       string `json:"serverName"`
	DataDir          string `json:"dataDir"`
}

// API holds the dependencies of the REST handlers. Optional services may be nil.
type API struct {
	Log      zerolog.Logger
	Config   *config.Config
	Library  *library.Service
	Scanner  *scanner.Scanner
	Bus      *events.Bus
	Playback *playback.Service
	System   func() SystemInfo
	// Context is the server's lifetime context, used for work that outlives a request.
	Context context.Context
	// Version is reported in the WebSocket hello message.
	Version string
	// Auth is set when logins are on (auth.enabled). Without it, every request is allowed.
	Auth *Auth
	// ListenBrainz, if set, submits plays and is set up on the Settings page.
	ListenBrainz *listenbrainz.Service

	// keepalive is how often an event stream pings its client and checks its login; 0 means 30 s.
	// Only tests set it.
	keepalive time.Duration
}

func (a *API) background() context.Context {
	if a.Context != nil {
		return a.Context
	}
	return context.Background()
}

// Register mounts every route on mux, under Prefix. With logins on, the whole tree sits behind
// Auth.protect, and each route declares who may call it.
func (a *API) Register(mux *http.ServeMux) {
	api := http.NewServeMux()
	route := func(level access, pattern string, fn func(w http.ResponseWriter, r *http.Request) error) {
		method, path, _ := strings.Cut(pattern, " ")
		api.Handle(method+" "+Prefix+path, a.guard(level, a.wrap(fn)))
	}
	h := func(pattern string, fn func(w http.ResponseWriter, r *http.Request) error) {
		route(accessUser, pattern, fn)
	}
	admin := func(pattern string, fn func(w http.ResponseWriter, r *http.Request) error) {
		route(accessAdmin, pattern, fn)
	}
	a.registerAuth(route)
	// Library
	h("GET /library/stats", a.stats)
	h("POST /library/match", a.match)
	h("GET /albums", a.albums)
	h("GET /albums/{id}", a.album)
	h("GET /artists", a.artists)
	h("GET /artists/{id}", a.artist)
	h("GET /genres", a.genres)
	h("GET /genres/{id}", a.genre)
	h("GET /tracks/{id}", a.track)
	h("GET /folders", a.folders)
	h("GET /search", a.search)
	h("GET /recent/added", a.recentAdded)
	h("GET /recent/played", a.recentPlayed)
	h("GET /random/albums", a.randomAlbums)
	a.registerPlaylists(h)
	a.registerAnnotations(h)
	// Admin
	admin("POST /scan", a.startScan)
	h("GET /scan", a.scanStatus)
	h("GET /settings", a.getSettings)
	admin("PUT /settings", a.putSettings)
	admin("PATCH /roots/{id}", a.patchRoot)
	admin("GET /system", a.system)
	// Devices and sessions
	if a.Playback != nil {
		a.registerPlayback(h)
	}
	if a.Bus != nil {
		api.Handle("GET "+Prefix+"/events", a.guard(accessUser, http.HandlerFunc(a.events)))
	}
	api.Handle(Prefix+"/", a.guard(accessUser, a.wrap(func(w http.ResponseWriter, r *http.Request) error {
		return errNotFound("no such endpoint: " + r.Method + " " + r.URL.Path)
	})))
	var root http.Handler = api
	if a.Auth != nil {
		root = a.Auth.protect(api)
	}
	mux.Handle(Prefix+"/", root)
}

// apiError is an error with an HTTP status and a machine-readable code.
type apiError struct {
	Status  int    `json:"-"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *apiError) Error() string { return e.Message }

func errBadRequest(msg string) error { return &apiError{http.StatusBadRequest, "bad_request", msg} }
func errNotFound(msg string) error   { return &apiError{http.StatusNotFound, "not_found", msg} }
func errConflict(msg string) error   { return &apiError{http.StatusConflict, "conflict", msg} }
func errBadGateway(msg string) error { return &apiError{http.StatusBadGateway, "bad_gateway", msg} }

func (a *API) wrap(fn func(w http.ResponseWriter, r *http.Request) error) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		err := fn(w, r)
		if err == nil {
			return
		}
		var ae *apiError
		switch {
		case errors.As(err, &ae):
		case errors.Is(err, library.ErrNotFound):
			ae = &apiError{http.StatusNotFound, "not_found", err.Error()}
		case errors.Is(err, library.ErrInvalid):
			ae = &apiError{http.StatusBadRequest, "bad_request", err.Error()}
		case errors.Is(err, library.ErrReadOnly):
			ae = &apiError{http.StatusForbidden, "read_only", err.Error()}
		case errors.Is(err, r.Context().Err()) && r.Context().Err() != nil:
			return
		default:
			if pe := mapPlaybackError(err); pe != nil {
				ae = pe
				break
			}
			a.Log.Error().Err(err).Str("method", r.Method).Str("path", r.URL.Path).Msg("api error")
			ae = &apiError{http.StatusInternalServerError, "internal", err.Error()}
		}
		writeAPIError(w, ae)
	})
}

// writeAPIError writes err (an *apiError) in the usual error shape.
func writeAPIError(w http.ResponseWriter, err error) {
	var ae *apiError
	if !errors.As(err, &ae) {
		ae = &apiError{http.StatusInternalServerError, "internal", err.Error()}
	}
	writeJSON(w, ae.Status, map[string]any{"error": ae})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func ok(w http.ResponseWriter, v any) error {
	writeJSON(w, http.StatusOK, v)
	return nil
}

func decode(r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(nil, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return errBadRequest("invalid JSON body: " + err.Error())
	}
	return nil
}

func pathID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, errBadRequest("invalid id " + strconv.Quote(r.PathValue("id")))
	}
	return id, nil
}

func queryInt(r *http.Request, name string) (int, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, errBadRequest("invalid " + name)
	}
	return n, nil
}

func queryInt64(r *http.Request, name string) (int64, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return 0, errBadRequest("invalid " + name)
	}
	return n, nil
}
