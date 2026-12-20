package rest

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/brassy/brassy/internal/library"
	"github.com/brassy/brassy/internal/listenbrainz"
	"github.com/brassy/brassy/internal/playback"
	"github.com/brassy/brassy/internal/scanner"
)

func (a *API) stats(w http.ResponseWriter, r *http.Request) error {
	st, err := a.Library.Stats(r.Context())
	if err != nil {
		return err
	}
	return ok(w, st)
}

func (a *API) match(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Items []library.MatchQuery `json:"items"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if len(body.Items) > library.MaxMatch {
		return errBadRequest(fmt.Sprintf("at most %d items", library.MaxMatch))
	}
	res, err := a.Library.Match(r.Context(), body.Items)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"results": res})
}

func (a *API) albums(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	f := library.AlbumFilter{
		Format: q.Get("format"), Query: q.Get("q"), Sort: q.Get("sort"), Order: q.Get("order"),
		Cursor: q.Get("cursor"),
	}
	var err error
	if f.ArtistID, err = queryInt64(r, "artistId"); err != nil {
		return err
	}
	if f.GenreID, err = queryInt64(r, "genreId"); err != nil {
		return err
	}
	if f.Year, err = queryInt(r, "year"); err != nil {
		return err
	}
	if f.Decade, err = queryInt(r, "decade"); err != nil {
		return err
	}
	if f.Limit, err = queryInt(r, "limit"); err != nil {
		return err
	}
	if f.Seed, err = queryInt64(r, "seed"); err != nil {
		return err
	}
	switch f.Sort {
	case "", "title", "artist", "year", "added", "random":
	default:
		return errBadRequest("sort must be title, artist, year, added or random")
	}
	switch f.Format {
	case "", "lossless", "hires":
	default:
		return errBadRequest("format must be lossless or hires")
	}
	page, err := a.Library.Albums(r.Context(), f)
	if err != nil {
		if strings.Contains(err.Error(), "cursor") {
			return errBadRequest(err.Error())
		}
		return err
	}
	return ok(w, page)
}

func (a *API) album(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	al, err := a.Library.Album(r.Context(), id)
	if err != nil {
		return err
	}
	return ok(w, al)
}

func (a *API) artists(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	f := library.ArtistFilter{Role: q.Get("role"), Query: q.Get("q"), Cursor: q.Get("cursor")}
	var err error
	if f.Limit, err = queryInt(r, "limit"); err != nil {
		return err
	}
	page, err := a.Library.Artists(r.Context(), f)
	if err != nil {
		return err
	}
	return ok(w, page)
}

func (a *API) artist(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	ar, err := a.Library.Artist(r.Context(), id)
	if err != nil {
		return err
	}
	return ok(w, ar)
}

func (a *API) genres(w http.ResponseWriter, r *http.Request) error {
	gs, err := a.Library.Genres(r.Context())
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"items": gs, "total": len(gs), "next": nil})
}

func (a *API) genre(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	g, err := a.Library.Genre(r.Context(), id)
	if err != nil {
		return err
	}
	return ok(w, g)
}

func (a *API) track(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	t, err := a.Library.Track(r.Context(), id)
	if err != nil {
		return err
	}
	return ok(w, t)
}

func (a *API) folders(w http.ResponseWriter, r *http.Request) error {
	f, err := a.Library.Folder(r.Context(), r.URL.Query().Get("path"))
	if err != nil {
		return err
	}
	return ok(w, f)
}

func (a *API) search(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	var types []string
	for t := range strings.SplitSeq(q.Get("types"), ",") {
		if t = strings.TrimSpace(t); t != "" {
			switch t {
			case "artist", "album", "track":
				types = append(types, t)
			default:
				return errBadRequest("types must be a list of artist, album and track")
			}
		}
	}
	limit, err := queryInt(r, "limit")
	if err != nil {
		return err
	}
	res, err := a.Library.Search(r.Context(), q.Get("q"), types, limit)
	if err != nil {
		return err
	}
	return ok(w, res)
}

func (a *API) recentAdded(w http.ResponseWriter, r *http.Request) error {
	limit, err := queryInt(r, "limit")
	if err != nil {
		return err
	}
	items, err := a.Library.RecentlyAdded(r.Context(), limit)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"items": items})
}

func (a *API) recentPlayed(w http.ResponseWriter, r *http.Request) error {
	limit, err := queryInt(r, "limit")
	if err != nil {
		return err
	}
	items, err := a.Library.RecentlyPlayed(r.Context(), limit)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"items": items})
}

func (a *API) randomAlbums(w http.ResponseWriter, r *http.Request) error {
	limit, err := queryInt(r, "limit")
	if err != nil {
		return err
	}
	items, err := a.Library.RandomAlbums(r.Context(), limit)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"items": items})
}

func (a *API) startScan(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Full bool `json:"full"`
	}
	if r.ContentLength != 0 {
		if err := decode(r, &body); err != nil {
			return err
		}
	}
	if a.Scanner.Status().Running {
		return errConflict(scanner.ErrBusy.Error())
	}
	go func() {
		// Detached from the request: the scan outlives it.
		if err := a.Scanner.TryScanAll(a.background(), body.Full); err != nil && !errors.Is(err, scanner.ErrBusy) {
			a.Log.Warn().Err(err).Msg("scan")
		}
	}()
	writeJSON(w, http.StatusAccepted, a.Scanner.Status())
	return nil
}

func (a *API) scanStatus(w http.ResponseWriter, r *http.Request) error {
	return ok(w, a.Scanner.Status())
}

// Settings is the runtime-editable configuration.
type Settings struct {
	MusicDirs   []scanner.Root      `json:"musicDirs"`
	ServerName  string              `json:"serverName"`
	UPnP        bool                `json:"upnp"`
	MediaServer bool                `json:"mediaServer"`
	Slimproto   bool                `json:"slimproto"`
	Subsonic    bool                `json:"subsonic"`
	Watch       bool                `json:"watch"`
	ReplayGain  playback.ReplayGain `json:"replayGain"`
	// ListenBrainz never holds the token.
	ListenBrainz listenbrainz.Status `json:"listenBrainz"`
}

func (a *API) settings(r *http.Request) (*Settings, error) {
	roots, err := a.Scanner.RootsWithAvailability(r.Context())
	if err != nil {
		return nil, err
	}
	if roots == nil {
		roots = []scanner.Root{}
	}
	var lb listenbrainz.Status
	if a.ListenBrainz != nil {
		if lb, err = a.ListenBrainz.Status(r.Context()); err != nil {
			return nil, err
		}
	}
	c := a.Config
	return &Settings{
		MusicDirs: roots, ServerName: c.ServerName, UPnP: c.UPnP.Enabled, MediaServer: c.UPnP.MediaServer,
		Slimproto: c.Slimproto.Enabled, Subsonic: c.Subsonic.Enabled, Watch: c.Scan.Watch,
		ReplayGain: a.Playback.ReplayGain(), ListenBrainz: lb,
	}, nil
}

func (a *API) getSettings(w http.ResponseWriter, r *http.Request) error {
	s, err := a.settings(r)
	if err != nil {
		return err
	}
	return ok(w, s)
}

// putSettings updates the music folders, ReplayGain and the ListenBrainz token. Protocol toggles are read
// from the config file at start-up and are reported here but not changed.
func (a *API) putSettings(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		MusicDirs  *[]string            `json:"musicDirs"`
		ReplayGain *playback.ReplayGain `json:"replayGain"`
		// ListenBrainz sets the user token; an empty one stops submitting plays.
		ListenBrainz *struct {
			Token string `json:"token"`
		} `json:"listenBrainz"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if body.ReplayGain != nil {
		if err := body.ReplayGain.Validate(); err != nil {
			return errBadRequest(err.Error())
		}
	}
	// The token is checked with ListenBrainz before anything changes, and stored last.
	var lb listenbrainz.Checked
	if body.ListenBrainz != nil {
		var err error
		if lb, err = a.checkListenBrainz(r.Context(), body.ListenBrainz.Token); err != nil {
			return err
		}
	}
	if body.ReplayGain != nil {
		if err := a.Playback.SetReplayGain(r.Context(), *body.ReplayGain); err != nil {
			return err
		}
	}
	if body.MusicDirs != nil {
		if err := a.setMusicDirs(r.Context(), *body.MusicDirs); err != nil {
			return err
		}
	}
	if body.ListenBrainz != nil {
		var err error
		if strings.TrimSpace(body.ListenBrainz.Token) == "" {
			err = a.ListenBrainz.Disconnect(r.Context())
		} else {
			_, err = a.ListenBrainz.Connect(r.Context(), lb)
		}
		if err != nil {
			return err
		}
	}
	return a.getSettings(w, r)
}

// checkListenBrainz checks a token with ListenBrainz; a blank token, which
// disconnects, needs no check.
func (a *API) checkListenBrainz(ctx context.Context, token string) (listenbrainz.Checked, error) {
	if a.ListenBrainz == nil {
		return listenbrainz.Checked{}, errBadRequest("ListenBrainz is not available")
	}
	if strings.TrimSpace(token) == "" {
		return listenbrainz.Checked{}, nil
	}
	lb, err := a.ListenBrainz.Check(ctx, token)
	switch {
	case errors.Is(err, listenbrainz.ErrInvalidToken):
		return lb, errBadRequest(err.Error())
	case err != nil:
		return lb, errBadGateway("could not check the token with ListenBrainz: " + err.Error())
	}
	return lb, nil
}

// setMusicDirs makes dirs the music folders: it adds the new ones, removes the
// ones not listed, and rescans in the background when any folder is listed.
func (a *API) setMusicDirs(ctx context.Context, dirs []string) error {
	roots, err := a.Scanner.Roots(ctx)
	if err != nil {
		return err
	}
	want := map[string]bool{}
	for _, d := range dirs {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		root, err := a.Scanner.AddRoot(ctx, d)
		if err != nil {
			return errBadRequest(err.Error())
		}
		want[root.Path] = true
	}
	for _, root := range roots {
		if !want[root.Path] {
			if err := a.Scanner.RemoveRoot(ctx, root.ID); err != nil {
				return err
			}
		}
	}
	if len(want) > 0 {
		go func() {
			if err := a.Scanner.ScanAll(a.background(), false); err != nil {
				a.Log.Warn().Err(err).Msg("scan after settings change")
			}
		}()
	}
	return nil
}

// patchRoot switches a music folder on or off. Switching one on rescans the library, since
// the scanner skipped the folder while it was off.
func (a *API) patchRoot(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if body.Enabled == nil {
		return errBadRequest("enabled is required")
	}
	root, changed, err := a.Scanner.SetRootEnabled(r.Context(), id, *body.Enabled)
	if errors.Is(err, scanner.ErrRootNotFound) {
		return errNotFound(err.Error())
	}
	if err != nil {
		return err
	}
	if changed && root.Enabled {
		go func() {
			if err := a.Scanner.ScanAll(a.background(), false); err != nil {
				a.Log.Warn().Err(err).Msg("scan after switching a music folder on")
			}
		}()
	}
	return ok(w, root)
}

func (a *API) system(w http.ResponseWriter, r *http.Request) error {
	if a.System == nil {
		return ok(w, SystemInfo{})
	}
	return ok(w, a.System())
}
