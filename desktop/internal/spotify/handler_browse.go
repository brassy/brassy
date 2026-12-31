package spotify

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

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
