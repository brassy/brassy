package spotify

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog/log"
)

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
