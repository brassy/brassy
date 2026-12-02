// Package subsonic implements the OpenSubsonic API under /rest, for apps such as
// Symfonium, Substreamer and Feishin. It maps the library's results to the
// Subsonic formats and serves media through the stream and artwork services.
package subsonic

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"encoding/xml"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode"

	"github.com/rs/zerolog"

	"github.com/tallica/music-server/internal/artwork"
	"github.com/tallica/music-server/internal/auth"
	"github.com/tallica/music-server/internal/config"
	"github.com/tallica/music-server/internal/events"
	"github.com/tallica/music-server/internal/library"
	"github.com/tallica/music-server/internal/scanner"
	"github.com/tallica/music-server/internal/stream"
)

// APIVersion is the Subsonic API version implemented.
const APIVersion = "1.16.1"

// Prefix is the mount point of the API.
const Prefix = "/rest/"

// API holds the dependencies of the OpenSubsonic handlers.
type API struct {
	Log     zerolog.Logger
	Config  config.SubsonicConfig
	Library *library.Service
	Scanner *scanner.Scanner
	Streams *stream.Handler
	Artwork *artwork.Service
	// Bus, if set, tells web clients when stars or ratings change.
	Bus *events.Bus
	// Context is the server's lifetime context, used for scans started by clients.
	Context context.Context
	// ServerVersion is reported as the server's version.
	ServerVersion string
	// Accounts, if set, logs apps in with musicd accounts instead of the subsonic.* settings.
	Accounts *Accounts

	routes map[string]handler
	raw    map[string]rawHandler
}

// handler answers an API call with a response to encode.
type handler func(c *call) (*response, error)

// rawHandler writes its own body, such as audio or an image. An error is
// answered as a Subsonic error when nothing has been written yet.
type rawHandler func(w http.ResponseWriter, c *call) error

// Register mounts the API on mux.
func (a *API) Register(mux *http.ServeMux) {
	a.routes, a.raw = a.handlers(), a.rawHandlers()
	mux.Handle(Prefix, a)
}

func (a *API) handlers() map[string]handler {
	return map[string]handler{
		// System
		"ping":                      a.ping,
		"getLicense":                a.getLicense,
		"getOpenSubsonicExtensions": a.getOpenSubsonicExtensions,
		"getUser":                   a.getUser,
		"getScanStatus":             a.getScanStatus,
		"startScan":                 a.startScan,
		// Browsing
		"getMusicFolders":   a.getMusicFolders,
		"getIndexes":        a.getIndexes,
		"getMusicDirectory": a.getMusicDirectory,
		"getArtists":        a.getArtists,
		"getArtist":         a.getArtist,
		"getAlbum":          a.getAlbum,
		"getSong":           a.getSong,
		"getGenres":         a.getGenres,
		"getArtistInfo":     a.getArtistInfo,
		"getArtistInfo2":    a.getArtistInfo2,
		"getAlbumInfo":      a.getAlbumInfo,
		"getAlbumInfo2":     a.getAlbumInfo,
		"getTopSongs":       a.getTopSongs,
		"getSimilarSongs":   a.getSimilarSongs,
		"getSimilarSongs2":  a.getSimilarSongs2,
		// Lists
		"getAlbumList":    a.getAlbumList,
		"getAlbumList2":   a.getAlbumList2,
		"getRandomSongs":  a.getRandomSongs,
		"getSongsByGenre": a.getSongsByGenre,
		"getStarred":      a.getStarred,
		"getStarred2":     a.getStarred2,
		"getNowPlaying":   a.getNowPlaying,
		// Searching
		"search2": a.search2,
		"search3": a.search3,
		// Playlists
		"getPlaylists":   a.getPlaylists,
		"getPlaylist":    a.getPlaylist,
		"createPlaylist": a.createPlaylist,
		"updatePlaylist": a.updatePlaylist,
		"deletePlaylist": a.deletePlaylist,
		// Annotation
		"star":      a.star,
		"unstar":    a.unstar,
		"setRating": a.setRating,
		"scrobble":  a.scrobble,
	}
}

func (a *API) rawHandlers() map[string]rawHandler {
	return map[string]rawHandler{
		"stream":      a.stream,
		"download":    a.download,
		"getCoverArt": a.getCoverArt,
	}
}

func (a *API) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// POST bodies carry the same parameters as the query string (the formPost extension).
	if err := r.ParseForm(); err != nil {
		a.write(w, r, failed(errMissing("malformed parameters")))
		return
	}
	c := &call{r: r, ctx: r.Context(), api: a}
	name := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, Prefix), ".view")
	// Apps ask for the extensions before logging in, so this one needs no credentials.
	if err := a.authenticate(c); err != nil && name != "getOpenSubsonicExtensions" {
		a.log(name, err)
		a.write(w, r, failed(err))
		return
	}
	if fn, ok := a.raw[name]; ok {
		if err := fn(w, c); err != nil {
			a.log(name, err)
			a.write(w, r, failed(err))
		}
		return
	}
	fn, ok := a.routes[name]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		a.write(w, r, failed(&apiError{Code: codeGeneric, Message: "unknown endpoint: " + name}))
		return
	}
	var err error
	if folderScoped[name] {
		err = a.scopeToFolder(c)
	}
	var resp *response
	if err == nil {
		resp, err = fn(c)
	}
	if err != nil {
		a.log(name, err)
		resp = failed(err)
	}
	a.write(w, r, resp)
}

func (a *API) log(name string, err error) {
	var ae *apiError
	if errors.As(err, &ae) {
		a.Log.Debug().Str("endpoint", name).Int("code", ae.Code).Str("message", ae.Message).Msg("subsonic error")
		return
	}
	a.Log.Warn().Err(err).Str("endpoint", name).Msg("subsonic request failed")
}

// write encodes resp as XML, JSON or JSONP, as the f parameter asks.
func (a *API) write(w http.ResponseWriter, r *http.Request, resp *response) {
	resp.Xmlns = "http://subsonic.org/restapi"
	resp.Version = APIVersion
	resp.Type = "musicd"
	resp.ServerVersion = a.ServerVersion
	resp.OpenSubsonic = true
	var body []byte
	var err error
	switch f := r.Form.Get("f"); f {
	case "json", "jsonp":
		body, err = json.Marshal(map[string]*response{"subsonic-response": resp})
		if cb := r.Form.Get("callback"); f == "jsonp" && cb != "" && validCallback(cb) {
			w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
			body = append(append([]byte(cb+"("), body...), ");"...)
		} else {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
		}
	default:
		body, err = xml.Marshal(resp)
		body = append([]byte(xml.Header), body...)
		w.Header().Set("Content-Type", "text/xml; charset=utf-8")
	}
	if err != nil {
		a.Log.Error().Err(err).Msg("encode subsonic response")
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	_, _ = w.Write(body)
}

// validCallback accepts JavaScript identifiers and dotted paths as JSONP callbacks.
func validCallback(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool {
		return r != '_' && r != '.' && r != '$' && !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) < 0
}

// authenticate checks the credentials (an API key, a token and salt, or a password) and sets
// c.user when they belong to a musicd account.
func (a *API) authenticate(c *call) error {
	u, p, t, s := c.str("u"), c.str("p"), c.str("t"), c.str("s")
	key := c.str("apiKey")
	switch {
	case key != "" && (u != "" || p != "" || t != "" || s != ""):
		return &apiError{Code: codeConflictingAuth, Message: "Multiple conflicting authentication mechanisms provided"}
	case key == "" && u == "":
		return errMissing("u")
	case key == "" && p == "" && (t == "" || s == ""):
		return errMissing("p or t and s")
	}
	if a.Accounts != nil {
		user, err := a.Accounts.login(c, key, u, p, t, s)
		if err != nil {
			return err
		}
		c.user = &user
		return nil
	}
	cfg := a.Config
	if key != "" {
		if cfg.APIKey == "" || !equal(key, cfg.APIKey) {
			return &apiError{Code: codeInvalidAPIKey, Message: "Invalid API key"}
		}
		return nil
	}
	if cfg.Username == "" || cfg.Password == "" || !equal(u, cfg.Username) || !passwordMatches(cfg.Password, p, t, s) {
		return errWrongCredentials
	}
	return nil
}

func equal(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// call is one API request with helpers for its parameters.
type call struct {
	r   *http.Request
	ctx context.Context
	api *API
	// user is the account that logged in; nil when logins use the subsonic.* settings.
	user *auth.User
}

// admin reports whether the caller may do admin things, such as starting a scan. Without
// accounts there is only the one configured user, who may.
func (c *call) admin() bool { return c.user == nil || c.user.IsAdmin }

func (c *call) str(name string) string { return c.r.Form.Get(name) }

func (c *call) strs(name string) []string { return c.r.Form[name] }

func (c *call) required(name string) (string, error) {
	v := c.r.Form.Get(name)
	if v == "" {
		return "", errMissing(name)
	}
	return v, nil
}

// int returns an integer parameter, or def when it is absent.
func (c *call) int(name string, def int) (int, error) {
	v := c.r.Form.Get(name)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, &apiError{Code: codeGeneric, Message: "invalid " + name + ": " + v}
	}
	return n, nil
}

func (c *call) bool(name string) bool {
	b, _ := strconv.ParseBool(c.r.Form.Get(name))
	return b
}

// Subsonic error codes.
const (
	codeGeneric          = 0
	codeMissing          = 10
	codeWrongCredentials = 40
	codeConflictingAuth  = 43
	codeInvalidAPIKey    = 44
	codeNotAuthorized    = 50
	codeNotFound         = 70
)

type apiError struct {
	Code    int    `xml:"code,attr" json:"code"`
	Message string `xml:"message,attr,omitempty" json:"message,omitempty"`
}

func (e *apiError) Error() string { return strconv.Itoa(e.Code) + ": " + e.Message }

func errMissing(name string) *apiError {
	return &apiError{Code: codeMissing, Message: "Required parameter is missing: " + name}
}

func errNotFound(what string) *apiError {
	return &apiError{Code: codeNotFound, Message: what + " not found"}
}

// failed turns an error into a failed response. Library errors keep their meaning.
func failed(err error) *response {
	var ae *apiError
	switch {
	case errors.As(err, &ae):
	case errors.Is(err, library.ErrNotFound):
		ae = &apiError{Code: codeNotFound, Message: "The requested data was not found"}
	case errors.Is(err, library.ErrReadOnly):
		ae = &apiError{Code: codeNotAuthorized, Message: "This playlist is imported from a file and cannot be changed"}
	case errors.Is(err, library.ErrInvalid):
		ae = &apiError{Code: codeGeneric, Message: err.Error()}
	default:
		ae = &apiError{Code: codeGeneric, Message: "internal error"}
	}
	return &response{Status: "failed", Error: ae}
}

func ok() *response { return &response{Status: "ok"} }
