package spotify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog/log"
	"golang.org/x/oauth2"
)

// apiBase is Spotify's Web API.
const apiBase = "https://api.spotify.com/v1"

const (
	// maxAnswer caps a Web API answer the client reads.
	maxAnswer = 1 << 20
	// defaultRetryAfter is the wait after a 429 without a usable Retry-After.
	defaultRetryAfter = 5 * time.Second
	// settingRetry is the pause before a setting command is sent again after a passing failure.
	settingRetry = 300 * time.Millisecond
)

// ErrForbidden means Spotify refused the account: it has no Premium, or isn't on the allowlist
// of the user's developer app.
var ErrForbidden = errors.New("spotify: account refused: Premium or allowlisting needed")

// RateLimitError means Spotify asked to wait RetryAfter before the next request.
type RateLimitError struct {
	RetryAfter time.Duration
}

func (e *RateLimitError) Error() string {
	return fmt.Sprintf("spotify: rate limited, retry after %s", e.RetryAfter)
}

// PlayerError is a player command Spotify refused for the playback's state, such as
// NO_ACTIVE_DEVICE or NO_NEXT_TRACK.
type PlayerError struct {
	Reason  string
	Message string
}

func (e *PlayerError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return e.Reason
}

// webAPI calls Spotify's player endpoints for one sign-in. Its client adds the sign-in's token;
// drop forgets the token, once Spotify no longer takes it.
type webAPI struct {
	base   string
	client *http.Client
	drop   func()
}

// Player is the account's playback, as the page gets it.
type Player struct {
	Device     *PlayerDevice `json:"device"`
	Playing    bool          `json:"playing"`
	Track      *Track        `json:"track"`
	PositionMS int64         `json:"positionMs"`
	Shuffle    bool          `json:"shuffle"`
	// Repeat is off, context or track.
	Repeat string `json:"repeat"`
	// Context is the album, playlist or other source the playback plays from; nil when Spotify
	// names none.
	Context *PlayerContext `json:"context"`
}

// PlayerContext names what a playback plays from. Type is album, playlist, artist, collection,
// show or another Spotify value.
type PlayerContext struct {
	URI  string `json:"uri"`
	Type string `json:"type"`
}

// PlayerDevice is the device the playback is on. Volume is nil when the device doesn't say or
// can't set it; a restricted device takes no Web API commands.
type PlayerDevice struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Type       string `json:"type"`
	Volume     *int   `json:"volume"`
	Restricted bool   `json:"restricted"`
}

// Track is what plays: a track, or a podcast episode with its show as the artist and album.
type Track struct {
	URI     string   `json:"uri"`
	Name    string   `json:"name"`
	Artists []string `json:"artists"`
	// ArtistURIs are the artists' URIs, one per entry of Artists and in its order, empty where
	// Spotify sent none; nil for an episode.
	ArtistURIs []string `json:"artistUris"`
	Album      string   `json:"album"`
	// AlbumURI is the album's URI, or empty when the item has none (an episode, a local file).
	AlbumURI   string `json:"albumUri"`
	CoverURL   string `json:"coverUrl"`
	DurationMS int64  `json:"durationMs"`
	// Explicit is whether Spotify marks the item as having explicit content.
	Explicit bool `json:"explicit"`
	// URL opens the item on open.spotify.com.
	URL string `json:"url"`
	// LinkedFrom is the URI an album or playlist lists when Spotify plays another copy of the
	// track in the account's market, under URI: the player reports that one.
	LinkedFrom string `json:"linkedFrom,omitempty"`
}

// AlbumSummary is an album a search or an artist's album list found.
type AlbumSummary struct {
	URI     string   `json:"uri"`
	Name    string   `json:"name"`
	Artists []string `json:"artists"`
	// ArtistURIs are the artists' URIs, in the order of Artists.
	ArtistURIs []string `json:"artistUris"`
	CoverURL   string   `json:"coverUrl"`
	// Year is the year of the release date, or empty when Spotify sent none.
	Year string `json:"year"`
	// Type is album, single or compilation.
	Type string `json:"type"`
	// URL opens the album on open.spotify.com.
	URL string `json:"url"`
}

// ShowSummary is a show (a podcast) the account saved. Spotify no longer sends a show's publisher.
type ShowSummary struct {
	URI      string `json:"uri"`
	Name     string `json:"name"`
	CoverURL string `json:"coverUrl"`
	// URL opens the show on open.spotify.com.
	URL string `json:"url"`
}

// PlaylistSummary is a playlist of the account's list of playlists.
type PlaylistSummary struct {
	URI      string `json:"uri"`
	Name     string `json:"name"`
	CoverURL string `json:"coverUrl"`
	// Owner is the owner's display name, or its id when it has none.
	Owner string `json:"owner"`
	// OwnerID is the owner's id, which is the account's for a playlist it owns.
	OwnerID string `json:"ownerId"`
	// SpotifyOwned is true for a playlist Spotify itself owns, such as a mix.
	SpotifyOwned bool `json:"spotifyOwned"`
	// Collaborative is true for a playlist whose followers may change it.
	Collaborative bool `json:"collaborative"`
	// Writable is true when tracks may be added: the account owns the playlist or it is
	// collaborative.
	Writable bool `json:"writable"`
	// Total is the number of items the playlist holds.
	Total int `json:"total"`
	// URL opens the playlist on open.spotify.com.
	URL string `json:"url"`
}

// ArtistSummary is an artist a search found.
type ArtistSummary struct {
	URI      string `json:"uri"`
	Name     string `json:"name"`
	CoverURL string `json:"coverUrl"`
	// URL opens the artist on open.spotify.com.
	URL string `json:"url"`
}

// Page is one page of a search's results of one type.
type Page[T any] struct {
	Items []T `json:"items"`
	Total int `json:"total"`
	// HasMore is true when Spotify has results after this page that a later offset can reach.
	HasMore bool `json:"hasMore"`
	// Next is the offset the following page starts at: this page's offset plus the items Spotify
	// sent, the skipped null ones included, so a page shorter than asked for loses nothing.
	Next int `json:"next"`
}

// CursorPage is one page of a list Spotify pages by cursor rather than offset.
type CursorPage[T any] struct {
	Items []T `json:"items"`
	Total int `json:"total"`
	// HasMore is true when Spotify has items after this page.
	HasMore bool `json:"hasMore"`
	// NextCursor is the cursor to ask the following page with, empty on the last page.
	NextCursor string `json:"nextCursor"`
}

// SearchResult is a search's answer: a page for each type asked for, nil for the others.
type SearchResult struct {
	Tracks  *Page[Track]         `json:"tracks"`
	Albums  *Page[AlbumSummary]  `json:"albums"`
	Artists *Page[ArtistSummary] `json:"artists"`
}

// Device is a Spotify Connect device of the account. Soloist is set by the handler.
type Device struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Type       string `json:"type"`
	Active     bool   `json:"active"`
	Volume     *int   `json:"volume"`
	Restricted bool   `json:"restricted"`
	Soloist    bool   `json:"soloist"`
}

// User is the signed-in account. Since February 2026 /me no longer says whether it has Premium.
type User struct {
	// ID is the account's Spotify id, which owns its playlists.
	ID   string `json:"-"`
	Name string `json:"name"`
}

type apiImage struct {
	URL   string `json:"url"`
	Width int    `json:"width"`
}

type apiDevice struct {
	ID           *string `json:"id"`
	Name         string  `json:"name"`
	Type         string  `json:"type"`
	IsActive     bool    `json:"is_active"`
	IsRestricted bool    `json:"is_restricted"`
	Volume       *int    `json:"volume_percent"`
	// SupportsVolume is nil when the answer leaves it out.
	SupportsVolume *bool `json:"supports_volume"`
}

// volume is the device's volume, or nil when it doesn't say or says it can't be set.
func (d *apiDevice) volume() *int {
	if d.SupportsVolume != nil && !*d.SupportsVolume {
		return nil
	}
	return d.Volume
}

type apiItem struct {
	URI          string            `json:"uri"`
	Name         string            `json:"name"`
	DurationMS   int64             `json:"duration_ms"`
	Explicit     bool              `json:"explicit"`
	ExternalURLs map[string]string `json:"external_urls"`
	Artists      []struct {
		URI  string `json:"uri"`
		Name string `json:"name"`
	} `json:"artists"`
	Album *struct {
		URI          string            `json:"uri"`
		Name         string            `json:"name"`
		ExternalURLs map[string]string `json:"external_urls"`
		Images       []apiImage        `json:"images"`
		Artists      []struct {
			URI  string `json:"uri"`
			Name string `json:"name"`
		} `json:"artists"`
	} `json:"album"`
	// An episode has its show and its own images.
	Show *struct {
		Name string `json:"name"`
	} `json:"show"`
	Images []apiImage `json:"images"`
	// ReleaseDate is an episode's: YYYY, YYYY-MM or YYYY-MM-DD.
	ReleaseDate string `json:"release_date"`
	// LinkedFrom is set on a track relinked for the market the request names.
	LinkedFrom *struct {
		URI string `json:"uri"`
	} `json:"linked_from"`
}

type apiPlayer struct {
	Device     *apiDevice `json:"device"`
	IsPlaying  bool       `json:"is_playing"`
	ProgressMS *int64     `json:"progress_ms"`
	Shuffle    bool       `json:"shuffle_state"`
	Repeat     string     `json:"repeat_state"`
	Item       *apiItem   `json:"item"`
	Context    *struct {
		URI  string `json:"uri"`
		Type string `json:"type"`
	} `json:"context"`
}

// Player returns the account's playback, or nil when nothing plays on any device.
func (a *webAPI) Player(ctx context.Context) (*Player, error) {
	var p apiPlayer
	status, err := a.do(ctx, http.MethodGet, "/me/player", url.Values{"additional_types": {"track,episode"}}, nil, &p)
	if err != nil || status == http.StatusNoContent {
		return nil, err
	}
	out := &Player{Playing: p.IsPlaying, Shuffle: p.Shuffle, Repeat: p.Repeat}
	if p.ProgressMS != nil {
		out.PositionMS = *p.ProgressMS
	}
	if d := p.Device; d != nil {
		out.Device = &PlayerDevice{
			ID: deref(d.ID), Name: d.Name, Type: d.Type, Volume: d.volume(), Restricted: d.IsRestricted,
		}
	}
	if p.Item != nil {
		out.Track = p.Item.track()
	}
	if c := p.Context; c != nil && c.URI != "" {
		out.Context = &PlayerContext{URI: c.URI, Type: c.Type}
	}
	return out, nil
}

// Queue returns the tracks and episodes queued after the one playing, the next first; none when
// nothing plays.
func (a *webAPI) Queue(ctx context.Context) ([]Track, error) {
	var q struct {
		Queue []*apiItem `json:"queue"`
	}
	if _, err := a.do(
		ctx,
		http.MethodGet,
		"/me/player/queue",
		url.Values{"additional_types": {"track,episode"}},
		nil,
		&q,
	); err != nil {
		return nil, err
	}
	out := []Track{}
	for _, it := range q.Queue {
		if it != nil {
			out = append(out, *it.track())
		}
	}
	return out, nil
}

const (
	// maxContextTracks caps the tracks a context answer lists, to bound the calls one costs.
	maxContextTracks = 500
	// pageSize is the most a page of album tracks, playlist items or saved tracks holds.
	pageSize = 50
	// likedSongsURL opens Liked Songs on open.spotify.com.
	likedSongsURL = "https://open.spotify.com/collection/tracks"
)

// Why PlayingContext.Tracks is nil.
const (
	// UnavailableReconnect means the sign-in lacks a scope the list needs.
	UnavailableReconnect = "reconnect"
	// UnavailableRestricted means Spotify refused the list, as for a playlist the user doesn't
	// own, or has none to give, as for an artist.
	UnavailableRestricted = "restricted"
)

// PlayingContext is an album, playlist, artist or Liked Songs, with its tracks in order. Tracks is
// nil when Spotify gives none, and Unavailable says why. Total is the count Spotify reports, which
// may exceed the maxContextTracks listed.
type PlayingContext struct {
	URI   string `json:"uri"`
	Type  string `json:"type"`
	Name  string `json:"name"`
	Owner string `json:"owner"`
	// OwnerID is a playlist's owner's id; it is empty for the other types.
	OwnerID     string  `json:"ownerId"`
	CoverURL    string  `json:"coverUrl"`
	URL         string  `json:"url"`
	Total       int     `json:"total"`
	Tracks      []Track `json:"tracks"`
	Unavailable string  `json:"unavailable"`
	// ReleaseDate (YYYY, YYYY-MM or YYYY-MM-DD) and Copyrights are set for an album only.
	ReleaseDate string      `json:"releaseDate,omitempty"`
	Copyrights  []Copyright `json:"copyrights,omitempty"`
	// The rest is set for a playlist only. SnapshotID is the version of its items, which an edit
	// sends back; Description, Public and Collaborative are its settings. Complete says that
	// Tracks holds every item, none cut off at maxContextTracks or skipped, so that a track's
	// position in Tracks is its position in the playlist.
	SnapshotID    string `json:"snapshotId"`
	Description   string `json:"description"`
	Public        bool   `json:"public"`
	Collaborative bool   `json:"collaborative"`
	Complete      bool   `json:"complete"`
}

// Copyright is one of an album's copyright statements; Type is C for the copyright, P for the
// sound recording's.
type Copyright struct {
	Text string `json:"text"`
	Type string `json:"type"`
}

// fromToken asks Spotify to relink a list's tracks for the account's market, as playback does,
// so that the player's track URI is one the list holds. Albums and an artist's albums are fetched
// for the account's market without it: the token's country takes priority there, and those
// endpoints document only country codes.
const fromToken = "from_token"

func marketQuery() url.Values { return url.Values{"market": {fromToken}} }

// apiPage is a page of a Web API list.
type apiPage[T any] struct {
	Items []T     `json:"items"`
	Next  *string `json:"next"`
	Total int     `json:"total"`
}

// Album returns the album id with its tracks, each carrying the album's name and cover.
func (a *webAPI) Album(ctx context.Context, id string) (*PlayingContext, error) {
	var al struct {
		Name         string            `json:"name"`
		TotalTracks  int               `json:"total_tracks"`
		ReleaseDate  string            `json:"release_date"`
		Copyrights   []Copyright       `json:"copyrights"`
		ExternalURLs map[string]string `json:"external_urls"`
		Images       []apiImage        `json:"images"`
		Artists      []struct {
			Name string `json:"name"`
		} `json:"artists"`
		Tracks apiPage[*apiItem] `json:"tracks"`
	}
	path := "/albums/" + url.PathEscape(id)
	if _, err := a.do(ctx, http.MethodGet, path, nil, nil, &al); err != nil {
		return nil, err
	}
	out := &PlayingContext{
		URI: "spotify:album:" + id, Type: "album", Name: al.Name, CoverURL: widest(al.Images),
		URL: openURL(al.ExternalURLs["spotify"]), Total: al.TotalTracks,
		ReleaseDate: al.ReleaseDate, Copyrights: al.Copyrights,
	}
	var artists []string
	for _, ar := range al.Artists {
		artists = append(artists, ar.Name)
	}
	out.Owner = strings.Join(artists, ", ")
	// The album's own track objects carry no album, so each gets the album's name and cover.
	track := func(it *apiItem) *Track {
		if it == nil {
			return nil
		}
		t := it.track()
		t.Album, t.AlbumURI, t.CoverURL = out.Name, out.URI, out.CoverURL
		return t
	}
	out.Tracks = appendTracks(make([]Track, 0, len(al.Tracks.Items)), al.Tracks.Items, track)
	if al.Tracks.Next != nil && len(al.Tracks.Items) > 0 {
		var err error
		out.Tracks, err = pageTracks(ctx, a, path+"/tracks", nil, len(al.Tracks.Items), out.Tracks, nil, track)
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Show returns the show id with its episodes as tracks, the newest first: Spotify documents no
// order, so they are sorted by release date, ties kept as Spotify sent them. An episode of this
// list carries no show, so each gets the show's name as its album, and as its artist when it has
// none. Owner is empty, since Spotify no longer sends a publisher.
func (a *webAPI) Show(ctx context.Context, id string) (*PlayingContext, error) {
	var sh struct {
		Name         string            `json:"name"`
		ExternalURLs map[string]string `json:"external_urls"`
		Images       []apiImage        `json:"images"`
	}
	path := "/shows/" + url.PathEscape(id)
	if _, err := a.do(ctx, http.MethodGet, path, nil, nil, &sh); err != nil {
		return nil, err
	}
	out := &PlayingContext{
		URI: "spotify:show:" + id, Type: "show", Name: sh.Name, CoverURL: widest(sh.Images),
		URL: openURL(sh.ExternalURLs["spotify"]),
	}
	var dates []string
	tracks, err := pageTracks(
		ctx,
		a,
		path+"/episodes",
		marketQuery(),
		0,
		[]Track{},
		&out.Total,
		func(it *apiItem) *Track {
			if it == nil {
				return nil
			}
			t := it.track()
			t.Album = sh.Name
			if len(t.Artists) == 0 {
				t.Artists = []string{sh.Name}
			}
			dates = append(dates, it.ReleaseDate)
			return t
		},
	)
	if err == nil {
		// dates is parallel to tracks: pageTracks adds a track for each call that returned one.
		order := make([]int, len(tracks))
		for i := range order {
			order[i] = i
		}
		slices.SortStableFunc(order, func(x, y int) int { return strings.Compare(dates[y], dates[x]) })
		sorted := make([]Track, len(tracks))
		for i, j := range order {
			sorted[i] = tracks[j]
		}
		tracks = sorted
	}
	return out, out.setTracks(tracks, err)
}

// Playlist returns the playlist id with its tracks and episodes. Spotify lists the items only for
// playlists the user owns or collaborates on; for others the tracks are unavailable, and so is the
// header when Spotify refuses it too.
func (a *webAPI) Playlist(ctx context.Context, id string) (*PlayingContext, error) {
	var pl struct {
		Name          string            `json:"name"`
		Description   *string           `json:"description"`
		SnapshotID    string            `json:"snapshot_id"`
		Public        *bool             `json:"public"`
		Collaborative bool              `json:"collaborative"`
		ExternalURLs  map[string]string `json:"external_urls"`
		Images        []apiImage        `json:"images"`
		Owner         *struct {
			ID          string  `json:"id"`
			DisplayName *string `json:"display_name"`
		} `json:"owner"`
		// Items is absent for a playlist whose items Spotify doesn't list.
		Items *struct {
			Total int `json:"total"`
		} `json:"items"`
	}
	path := "/playlists/" + url.PathEscape(id)
	q := url.Values{
		"fields": {
			"name,description,snapshot_id,public,collaborative,external_urls,images,owner(id,display_name),items(total)",
		},
	}
	out := &PlayingContext{URI: "spotify:playlist:" + id, Type: "playlist"}
	// A sign-in without the playlist scopes can't read even the header of a private playlist.
	if _, err := a.do(ctx, http.MethodGet, path, q, nil, &pl); err != nil {
		return out, out.setTracks(nil, err)
	}
	out.Name, out.CoverURL, out.URL = pl.Name, widest(pl.Images), openURL(pl.ExternalURLs["spotify"])
	out.SnapshotID, out.Description, out.Public, out.Collaborative = pl.SnapshotID, playlistDescription(
		pl.Description,
	), pl.Public != nil &&
		*pl.Public, pl.Collaborative
	if o := pl.Owner; o != nil {
		out.OwnerID = o.ID
		if out.Owner = deref(o.DisplayName); out.Owner == "" {
			out.Owner = o.ID
		}
	}
	tracks, err := pageTracks(
		ctx,
		a,
		path+"/items",
		url.Values{"additional_types": {"track,episode"}, "market": {fromToken}},
		0,
		[]Track{},
		&out.Total,
		func(e struct {
			Item *apiItem `json:"item"`
		},
		) *Track {
			if e.Item == nil {
				return nil
			}
			return e.Item.track()
		},
	)
	if pl.Items != nil {
		out.Total = pl.Items.Total
	}
	if err := out.setTracks(tracks, err); err != nil {
		return out, err
	}
	out.Complete = out.Tracks != nil && pl.Items != nil && len(out.Tracks) == pl.Items.Total
	return out, nil
}

// playlistDescription is a playlist's description as the user wrote it. Spotify answers the
// text "null", not an empty one, for a playlist made without a description (seen on a playlist
// made through the API), which the edit dialog would show as a description.
func playlistDescription(d *string) string {
	if v := deref(d); v != "null" {
		return v
	}
	return ""
}

// PlaylistHeader is a playlist's name, cover and link, without its items.
type PlaylistHeader struct {
	Name     string
	CoverURL string
	URL      string
}

// PlaylistHeader returns the playlist id's name, cover and link in one call.
func (a *webAPI) PlaylistHeader(ctx context.Context, id string) (PlaylistHeader, error) {
	var pl struct {
		Name         string            `json:"name"`
		ExternalURLs map[string]string `json:"external_urls"`
		Images       []apiImage        `json:"images"`
	}
	q := url.Values{"fields": {"name,images,external_urls"}}
	if _, err := a.do(ctx, http.MethodGet, "/playlists/"+url.PathEscape(id), q, nil, &pl); err != nil {
		return PlaylistHeader{}, err
	}
	return PlaylistHeader{Name: pl.Name, CoverURL: widest(pl.Images), URL: openURL(pl.ExternalURLs["spotify"])}, nil
}

// Played is a track from the account's listening history, and what it played from: Context is
// nil when Spotify names none.
type Played struct {
	Track    Track
	PlayedAt string
	Context  *PlayerContext
	// album and artists are what the track says of its album and artists, which name an album or
	// artist context without another call.
	album   *playedAlbum
	artists []playedArtist
}

type playedAlbum struct {
	uri, name, coverURL, url string
	artists                  []playedArtist
}

type playedArtist struct {
	uri, name string
}

// maxRecentlyPlayed is the most tracks Spotify lists from the listening history in one call.
const maxRecentlyPlayed = 50

// RecentlyPlayed returns the account's last played tracks, the newest first, those played before
// the unix-ms time before when it isn't empty. Spotify lists tracks only, never episodes. full
// reports that Spotify answered the most it sends, so it may have older plays.
func (a *webAPI) RecentlyPlayed(ctx context.Context, before string) (played []Played, full bool, err error) {
	var body struct {
		Items []struct {
			Track    *apiItem `json:"track"`
			PlayedAt string   `json:"played_at"`
			Context  *struct {
				URI  string `json:"uri"`
				Type string `json:"type"`
			} `json:"context"`
		} `json:"items"`
	}
	q := url.Values{"limit": {strconv.Itoa(maxRecentlyPlayed)}}
	if before != "" {
		q.Set("before", before)
	}
	if _, err := a.do(ctx, http.MethodGet, "/me/player/recently-played", q, nil, &body); err != nil {
		return nil, false, err
	}
	out := make([]Played, 0, len(body.Items))
	for _, it := range body.Items {
		if it.Track == nil {
			continue
		}
		p := Played{Track: *it.Track.track(), PlayedAt: it.PlayedAt}
		if c := it.Context; c != nil && c.URI != "" {
			p.Context = &PlayerContext{URI: c.URI, Type: c.Type}
		}
		if al := it.Track.Album; al != nil {
			p.album = &playedAlbum{
				uri:      al.URI,
				name:     al.Name,
				coverURL: widest(al.Images),
				url:      openURL(al.ExternalURLs["spotify"]),
			}
			for _, ar := range al.Artists {
				p.album.artists = append(p.album.artists, playedArtist{uri: ar.URI, name: ar.Name})
			}
		}
		for _, ar := range it.Track.Artists {
			p.artists = append(p.artists, playedArtist{uri: ar.URI, name: ar.Name})
		}
		out = append(out, p)
	}
	return out, len(body.Items) >= maxRecentlyPlayed, nil
}

// SavedTracks returns Liked Songs, the newest first. Owner is left for the caller, which knows
// the account's name.
func (a *webAPI) SavedTracks(ctx context.Context) (*PlayingContext, error) {
	out := &PlayingContext{Type: "collection", Name: "Liked Songs", URL: likedSongsURL}
	tracks, err := pageTracks(ctx, a, "/me/tracks", marketQuery(), 0, []Track{}, &out.Total,
		func(e struct {
			Track *apiItem `json:"track"`
		},
		) *Track {
			if e.Track == nil {
				return nil
			}
			return e.Track.track()
		})
	return out, out.setTracks(tracks, err)
}

// Artist returns the artist id's name and image. Spotify no longer lists an artist's top tracks
// for a developer app, so the tracks are unavailable.
func (a *webAPI) Artist(ctx context.Context, id string) (*PlayingContext, error) {
	var ar struct {
		Name         string            `json:"name"`
		ExternalURLs map[string]string `json:"external_urls"`
		Images       []apiImage        `json:"images"`
	}
	if _, err := a.do(ctx, http.MethodGet, "/artists/"+url.PathEscape(id), nil, nil, &ar); err != nil {
		return nil, err
	}
	return &PlayingContext{
		URI: "spotify:artist:" + id, Type: "artist", Name: ar.Name, CoverURL: widest(ar.Images),
		URL: openURL(ar.ExternalURLs["spotify"]), Unavailable: UnavailableRestricted,
	}, nil
}

// setTracks keeps a list's tracks, or marks them unavailable when Spotify refused the list with a
// 403 or 404. The playback already proves the account, so such a refusal is about the list. It
// returns any other error.
func (c *PlayingContext) setTracks(tracks []Track, err error) error {
	switch {
	case err == nil:
		c.Tracks = tracks
	case refused(err):
		c.Unavailable = UnavailableRestricted
	default:
		return err
	}
	return nil
}

// refused says whether err is a 403 or 404 answer.
func refused(err error) bool {
	var pe *PlayerError
	var se *statusError
	return errors.Is(err, ErrForbidden) || errors.As(err, &pe) ||
		errors.As(err, &se) && (se.status == http.StatusForbidden || se.status == http.StatusNotFound)
}

// pageTracks fetches path's pages of up to pageSize items from offset, adding the tracks each
// item gives to tracks, until Spotify has no next page or maxContextTracks items were read. It
// sets total, when not nil, to the count Spotify reports. track returns nil for an item that isn't
// one, such as a removed track.
func pageTracks[T any](
	ctx context.Context,
	a *webAPI,
	path string,
	q url.Values,
	offset int,
	tracks []Track,
	total *int,
	track func(T) *Track,
) ([]Track, error) {
	pq := url.Values{}
	maps.Copy(pq, q)
	pq.Set("limit", strconv.Itoa(pageSize))
	for offset < maxContextTracks {
		pq.Set("offset", strconv.Itoa(offset))
		var page apiPage[T]
		if _, err := a.do(ctx, http.MethodGet, path, pq, nil, &page); err != nil {
			return nil, err
		}
		if total != nil {
			*total = page.Total
		}
		n := min(len(page.Items), maxContextTracks-offset)
		tracks = appendTracks(tracks, page.Items[:n], track)
		offset += n
		if page.Next == nil || n == 0 {
			break
		}
	}
	return tracks, nil
}

// appendTracks adds the tracks the items give to tracks, skipping those that give none.
func appendTracks[T any](tracks []Track, items []T, track func(T) *Track) []Track {
	for _, it := range items {
		if t := track(it); t != nil {
			tracks = append(tracks, *t)
		}
	}
	return tracks
}

// widest is the URL of the widest image. Spotify does not list every kind of
// item widest first, and some images carry no width, so the first of equals wins.
func widest(images []apiImage) string {
	best := -1
	for i, im := range images {
		if im.URL != "" && (best < 0 || im.Width > images[best].Width) {
			best = i
		}
	}
	if best < 0 {
		return ""
	}
	return images[best].URL
}

func (it *apiItem) track() *Track {
	t := &Track{
		URI: it.URI, Name: it.Name, DurationMS: it.DurationMS, Explicit: it.Explicit,
		URL: openURL(it.ExternalURLs["spotify"]),
	}
	if l := it.LinkedFrom; l != nil && l.URI != it.URI {
		t.LinkedFrom = l.URI
	}
	for _, a := range it.Artists {
		t.Artists = append(t.Artists, a.Name)
		t.ArtistURIs = append(t.ArtistURIs, a.URI)
	}
	images := it.Images
	if it.Album != nil {
		t.Album, t.AlbumURI = it.Album.Name, it.Album.URI
		images = it.Album.Images
	}
	if it.Show != nil {
		t.Album = it.Show.Name
		if len(t.Artists) == 0 {
			t.Artists = []string{it.Show.Name}
		}
	}
	t.CoverURL = widest(images)
	return t
}

// openURL passes on a link to open.spotify.com, and nothing else the page would open.
func openURL(u string) string {
	if strings.HasPrefix(u, "https://open.spotify.com/") {
		return u
	}
	return ""
}

// searchLimit is the most items Spotify returns per type for a search request.
const searchLimit = 10

// Search looks q up among the types (track, album, artist), searchLimit items of each from
// offset. Items Spotify sends as null are skipped.
func (a *webAPI) Search(ctx context.Context, q string, types []string, offset int) (*SearchResult, error) {
	query := url.Values{
		"q": {q}, "type": {strings.Join(types, ",")}, "limit": {strconv.Itoa(searchLimit)},
		"offset": {strconv.Itoa(offset)},
	}
	var body struct {
		Tracks  *apiPage[*apiItem]   `json:"tracks"`
		Albums  *apiPage[*apiAlbum]  `json:"albums"`
		Artists *apiPage[*apiArtist] `json:"artists"`
	}
	if _, err := a.do(ctx, http.MethodGet, "/search", query, nil, &body); err != nil {
		return nil, err
	}
	out := &SearchResult{}
	for _, t := range types {
		switch t {
		case "track":
			out.Tracks = searchPage(body.Tracks, offset, (*apiItem).track)
		case "album":
			out.Albums = searchPage(body.Albums, offset, (*apiAlbum).summary)
		case "artist":
			out.Artists = searchPage(body.Artists, offset, (*apiArtist).summary)
		}
	}
	return out, nil
}

// ArtistAlbums lists the releases of the artist id in group (album, single, compilation or
// appears_on; albums and singles when empty), searchLimit of them from offset. Items Spotify sends
// as null are skipped.
func (a *webAPI) ArtistAlbums(ctx context.Context, id, group string, offset int) (*Page[AlbumSummary], error) {
	if group == "" {
		group = "album,single"
	}
	query := url.Values{
		"include_groups": {group}, "limit": {strconv.Itoa(searchLimit)},
		"offset": {strconv.Itoa(offset)},
	}
	var body apiPage[*apiAlbum]
	if _, err := a.do(ctx, http.MethodGet, "/artists/"+id+"/albums", query, nil, &body); err != nil {
		return nil, err
	}
	return searchPage(&body, offset, (*apiAlbum).summary), nil
}

// Track returns the track id as the Web API describes it, with its artists' and album's URIs.
func (a *webAPI) Track(ctx context.Context, id string) (*Track, error) {
	var it apiItem
	if _, err := a.do(ctx, http.MethodGet, "/tracks/"+url.PathEscape(id), nil, nil, &it); err != nil {
		return nil, err
	}
	return it.track(), nil
}

// searchPage maps a page's items, skipping null ones and those summary gives nothing for. A type
// Spotify left out of its answer is an empty page.
func searchPage[A, T any](p *apiPage[*A], offset int, summary func(*A) *T) *Page[T] {
	out := &Page[T]{Items: []T{}, Next: offset}
	if p == nil {
		return out
	}
	for _, it := range p.Items {
		if it == nil {
			continue
		}
		if v := summary(it); v != nil {
			out.Items = append(out.Items, *v)
		}
	}
	out.Total = p.Total
	out.Next = offset + len(p.Items)
	out.HasMore = out.Next < p.Total && out.Next <= maxSearchOffset
	return out
}

type apiAlbum struct {
	URI          string            `json:"uri"`
	Name         string            `json:"name"`
	AlbumType    string            `json:"album_type"`
	ReleaseDate  string            `json:"release_date"`
	ExternalURLs map[string]string `json:"external_urls"`
	Images       []apiImage        `json:"images"`
	Artists      []struct {
		URI  string `json:"uri"`
		Name string `json:"name"`
	} `json:"artists"`
}

func (al *apiAlbum) summary() *AlbumSummary {
	out := &AlbumSummary{
		URI: al.URI, Name: al.Name, Artists: []string{}, ArtistURIs: []string{}, CoverURL: widest(al.Images),
		Type: al.AlbumType, URL: openURL(al.ExternalURLs["spotify"]),
	}
	// The release date is YYYY, YYYY-MM or YYYY-MM-DD.
	if y, _, _ := strings.Cut(al.ReleaseDate, "-"); len(y) == 4 {
		out.Year = y
	}
	for _, ar := range al.Artists {
		out.Artists = append(out.Artists, ar.Name)
		out.ArtistURIs = append(out.ArtistURIs, ar.URI)
	}
	return out
}

// homeLimit is the most items one page of the account's playlists, saved albums or top artists holds.
const homeLimit = 20

// spotifyOwnerID is the id Spotify's own playlists have as their owner.
const spotifyOwnerID = "spotify"

// Playlists lists the account accountID's playlists, homeLimit of them from offset. Items Spotify
// sends as null are skipped.
func (a *webAPI) Playlists(ctx context.Context, accountID string, offset int) (*Page[PlaylistSummary], error) {
	var body apiPage[*apiPlaylist]
	if _, err := a.do(ctx, http.MethodGet, "/me/playlists", homeQuery(offset), nil, &body); err != nil {
		return nil, err
	}
	return searchPage(&body, offset, func(p *apiPlaylist) *PlaylistSummary { return p.summary(accountID) }), nil
}

// SavedAlbums lists the albums the account saved, homeLimit of them from offset, the newest
// first. Items Spotify sends as null are skipped. Like the other album endpoints it takes no
// market, since the token's country applies.
func (a *webAPI) SavedAlbums(ctx context.Context, offset int) (*Page[AlbumSummary], error) {
	var body apiPage[*apiSavedAlbum]
	if _, err := a.do(ctx, http.MethodGet, "/me/albums", homeQuery(offset), nil, &body); err != nil {
		return nil, err
	}
	return searchPage(&body, offset, (*apiSavedAlbum).summary), nil
}

// SavedShows lists the shows the account saved, homeLimit of them from offset, the newest first.
// Items Spotify sends as null are skipped.
func (a *webAPI) SavedShows(ctx context.Context, offset int) (*Page[ShowSummary], error) {
	var body apiPage[*apiSavedShow]
	if _, err := a.do(ctx, http.MethodGet, "/me/shows", homeQuery(offset), nil, &body); err != nil {
		return nil, err
	}
	return searchPage(&body, offset, (*apiSavedShow).summary), nil
}

// TopArtists lists the account's most played artists of the last six months, homeLimit of them.
// Items Spotify sends as null are skipped.
func (a *webAPI) TopArtists(ctx context.Context) (*Page[ArtistSummary], error) {
	q := homeQuery(0)
	q.Set("time_range", "medium_term")
	var body apiPage[*apiArtist]
	if _, err := a.do(ctx, http.MethodGet, "/me/top/artists", q, nil, &body); err != nil {
		return nil, err
	}
	return searchPage(&body, 0, (*apiArtist).summary), nil
}

// FollowedArtists lists the artists the account follows, homeLimit of them after the artist id
// after, "" for the first page. Items Spotify sends as null are skipped. The next cursor is
// Spotify's last artist id, and empty when Spotify has no next page.
func (a *webAPI) FollowedArtists(ctx context.Context, after string) (*CursorPage[ArtistSummary], error) {
	q := url.Values{"type": {"artist"}, "limit": {strconv.Itoa(homeLimit)}}
	if after != "" {
		q.Set("after", after)
	}
	var body struct {
		Artists *struct {
			apiPage[*apiArtist]
			Cursors struct {
				After string `json:"after"`
			} `json:"cursors"`
		} `json:"artists"`
	}
	if _, err := a.do(ctx, http.MethodGet, "/me/following", q, nil, &body); err != nil {
		return nil, err
	}
	out := &CursorPage[ArtistSummary]{Items: []ArtistSummary{}}
	if body.Artists == nil {
		return out, nil
	}
	for _, it := range body.Artists.Items {
		if it != nil {
			out.Items = append(out.Items, *it.summary())
		}
	}
	out.Total = body.Artists.Total
	if body.Artists.Next != nil && *body.Artists.Next != "" {
		out.NextCursor = body.Artists.Cursors.After
	}
	out.HasMore = out.NextCursor != ""
	return out, nil
}

func homeQuery(offset int) url.Values {
	return url.Values{"limit": {strconv.Itoa(homeLimit)}, "offset": {strconv.Itoa(offset)}}
}

type apiPlaylist struct {
	URI          string            `json:"uri"`
	Name         string            `json:"name"`
	ExternalURLs map[string]string `json:"external_urls"`
	Images       []apiImage        `json:"images"`
	Owner        struct {
		ID          string `json:"id"`
		DisplayName string `json:"display_name"`
	} `json:"owner"`
	Collaborative bool `json:"collaborative"`
	// Items replaces the deprecated tracks object, which Spotify may stop sending.
	Items struct {
		Total int `json:"total"`
	} `json:"items"`
}

// summary is the playlist as the account accountID, "" when unknown, sees it.
func (p *apiPlaylist) summary(accountID string) *PlaylistSummary {
	owner := p.Owner.DisplayName
	if owner == "" {
		owner = p.Owner.ID
	}
	return &PlaylistSummary{
		URI: p.URI, Name: p.Name, CoverURL: widest(p.Images), Owner: owner, OwnerID: p.Owner.ID,
		SpotifyOwned: p.Owner.ID == spotifyOwnerID, Collaborative: p.Collaborative,
		Writable: p.Collaborative || (accountID != "" && p.Owner.ID == accountID),
		Total:    p.Items.Total, URL: openURL(p.ExternalURLs["spotify"]),
	}
}

// apiSavedAlbum is an item of the account's saved albums: the album and when it was saved.
type apiSavedAlbum struct {
	Album *apiAlbum `json:"album"`
}

func (s *apiSavedAlbum) summary() *AlbumSummary {
	if s.Album == nil {
		return nil
	}
	return s.Album.summary()
}

// apiSavedShow is an item of the account's saved shows: the show and when it was saved.
type apiSavedShow struct {
	Show *struct {
		URI          string            `json:"uri"`
		Name         string            `json:"name"`
		ExternalURLs map[string]string `json:"external_urls"`
		Images       []apiImage        `json:"images"`
	} `json:"show"`
}

func (s *apiSavedShow) summary() *ShowSummary {
	if s.Show == nil {
		return nil
	}
	return &ShowSummary{
		URI:      s.Show.URI,
		Name:     s.Show.Name,
		CoverURL: widest(s.Show.Images),
		URL:      openURL(s.Show.ExternalURLs["spotify"]),
	}
}

type apiArtist struct {
	URI          string            `json:"uri"`
	Name         string            `json:"name"`
	ExternalURLs map[string]string `json:"external_urls"`
	Images       []apiImage        `json:"images"`
}

func (ar *apiArtist) summary() *ArtistSummary {
	return &ArtistSummary{
		URI: ar.URI, Name: ar.Name, CoverURL: widest(ar.Images), URL: openURL(ar.ExternalURLs["spotify"]),
	}
}

// Devices returns the account's Spotify Connect devices. One without an id can't be
// controlled, so it is restricted.
func (a *webAPI) Devices(ctx context.Context) ([]Device, error) {
	var body struct {
		Devices []apiDevice `json:"devices"`
	}
	if _, err := a.do(ctx, http.MethodGet, "/me/player/devices", nil, nil, &body); err != nil {
		return nil, err
	}
	out := make([]Device, 0, len(body.Devices))
	for _, d := range body.Devices {
		id := deref(d.ID)
		out = append(out, Device{
			ID: id, Name: d.Name, Type: d.Type, Active: d.IsActive, Volume: d.volume(),
			Restricted: d.IsRestricted || id == "",
		})
	}
	return out, nil
}

// Me returns the signed-in account's id and name: its display name, or its id when it has none.
func (a *webAPI) Me(ctx context.Context) (*User, error) {
	var me struct {
		ID          string  `json:"id"`
		DisplayName *string `json:"display_name"`
	}
	if _, err := a.do(ctx, http.MethodGet, "/me", nil, nil, &me); err != nil {
		return nil, err
	}
	name := deref(me.DisplayName)
	if name == "" {
		name = me.ID
	}
	return &User{ID: me.ID, Name: name}, nil
}

// Transfer moves the playback to the device id, and starts it there when play is set. Spotify
// takes exactly one id.
func (a *webAPI) Transfer(ctx context.Context, id string, play bool) error {
	body := struct {
		DeviceIDs []string `json:"device_ids"`
		Play      bool     `json:"play"`
	}{[]string{id}, play}
	_, err := a.do(ctx, http.MethodPut, "/me/player", nil, body, nil)
	return err
}

// AddToQueue adds the track or episode uri to the end of the queue, on deviceID or, when it is
// "", on the active device.
func (a *webAPI) AddToQueue(ctx context.Context, uri, deviceID string) error {
	q := url.Values{"uri": {uri}}
	if deviceID != "" {
		q.Set("device_id", deviceID)
	}
	_, err := a.do(ctx, http.MethodPost, "/me/player/queue", q, nil, nil)
	return err
}

// Library saves the tracks, albums and shows, and follows the artists and playlists, in uris.
func (a *webAPI) Library(ctx context.Context, uris []string) error {
	_, err := a.do(ctx, http.MethodPut, "/me/library", urisQuery(uris), nil, nil)
	return err
}

// Unlibrary removes the items in uris from the library, as Library added them.
func (a *webAPI) Unlibrary(ctx context.Context, uris []string) error {
	_, err := a.do(ctx, http.MethodDelete, "/me/library", urisQuery(uris), nil, nil)
	return err
}

// LibraryContains says for each of uris, in order, whether the library holds it.
func (a *webAPI) LibraryContains(ctx context.Context, uris []string) ([]bool, error) {
	var saved []bool
	if _, err := a.do(ctx, http.MethodGet, "/me/library/contains", urisQuery(uris), nil, &saved); err != nil {
		return nil, err
	}
	if len(saved) != len(uris) {
		return nil, fmt.Errorf("spotify: library contains answered %d values for %d items", len(saved), len(uris))
	}
	return saved, nil
}

func urisQuery(uris []string) url.Values { return url.Values{"uris": {strings.Join(uris, ",")}} }

// PlaylistRef names a playlist the account made.
type PlaylistRef struct {
	URI  string `json:"uri"`
	Name string `json:"name"`
}

// CreatePlaylist makes an empty playlist of the account, public or private.
func (a *webAPI) CreatePlaylist(ctx context.Context, name string, public bool) (*PlaylistRef, error) {
	body := struct {
		Name   string `json:"name"`
		Public bool   `json:"public"`
	}{name, public}
	var pl PlaylistRef
	if _, err := a.do(ctx, http.MethodPost, "/me/playlists", nil, body, &pl); err != nil {
		return nil, err
	}
	if pl.URI == "" {
		return nil, errors.New("spotify: create playlist answered no URI")
	}
	return &pl, nil
}

// AddPlaylistItems adds the tracks and episodes in uris to the end of the playlist id.
func (a *webAPI) AddPlaylistItems(ctx context.Context, id string, uris []string) error {
	body := struct {
		URIs []string `json:"uris"`
	}{uris}
	_, err := a.do(ctx, http.MethodPost, "/playlists/"+url.PathEscape(id)+"/items", nil, body, nil)
	return err
}

// PlaylistChanges are the settings of a playlist to change: a nil field stays as it is, and an
// empty Description clears it.
type PlaylistChanges struct {
	Name        *string `json:"name,omitempty"`
	Description *string `json:"description,omitempty"`
	Public      *bool   `json:"public,omitempty"`
}

// UpdatePlaylist changes the name, description or visibility of the playlist id, which the
// account owns.
func (a *webAPI) UpdatePlaylist(ctx context.Context, id string, c PlaylistChanges) error {
	_, err := a.do(ctx, http.MethodPut, "/playlists/"+url.PathEscape(id), nil, c, nil)
	return err
}

// UploadPlaylistCover replaces the cover of the playlist id, which the account owns, with a JPEG
// given as its base64 text, which Spotify takes as the body (it answers 202).
func (a *webAPI) UploadPlaylistCover(ctx context.Context, id, jpegBase64 string) error {
	_, err := a.send(
		ctx,
		http.MethodPut,
		"/playlists/"+url.PathEscape(id)+"/images",
		nil,
		"image/jpeg",
		[]byte(jpegBase64),
		nil,
	)
	return err
}

// snapshotAnswer is what Spotify answers to a change of a playlist's items.
type snapshotAnswer struct {
	SnapshotID string `json:"snapshot_id"`
}

// RemovePlaylistItems removes the tracks and episodes in uris, by URI, from the playlist id (a
// URI the playlist holds twice may go once or both times: to verify), and returns its new
// snapshot id. With a snapshotID, Spotify removes from that version of the playlist.
func (a *webAPI) RemovePlaylistItems(ctx context.Context, id string, uris []string, snapshotID string) (string, error) {
	type item struct {
		URI string `json:"uri"`
	}
	body := struct {
		Items      []item `json:"items"`
		SnapshotID string `json:"snapshot_id,omitempty"`
	}{Items: make([]item, len(uris)), SnapshotID: snapshotID}
	for i, u := range uris {
		body.Items[i] = item{u}
	}
	var out snapshotAnswer
	if _, err := a.do(ctx, http.MethodDelete, "/playlists/"+url.PathEscape(id)+"/items", nil, body, &out); err != nil {
		return "", err
	}
	return out.SnapshotID, nil
}

// ReorderPlaylistItems moves the rangeLength items from rangeStart (0 sends none, which Spotify
// reads as 1) to before position insertBefore of the playlist id and returns its new snapshot id.
func (a *webAPI) ReorderPlaylistItems(
	ctx context.Context,
	id string,
	rangeStart, insertBefore, rangeLength int,
	snapshotID string,
) (string, error) {
	body := struct {
		RangeStart   int    `json:"range_start"`
		InsertBefore int    `json:"insert_before"`
		RangeLength  int    `json:"range_length,omitempty"`
		SnapshotID   string `json:"snapshot_id,omitempty"`
	}{rangeStart, insertBefore, rangeLength, snapshotID}
	var out snapshotAnswer
	if _, err := a.do(ctx, http.MethodPut, "/playlists/"+url.PathEscape(id)+"/items", nil, body, &out); err != nil {
		return "", err
	}
	return out.SnapshotID, nil
}

// Play resumes the playback.
func (a *webAPI) Play(ctx context.Context) error { return a.setting(ctx, "play", nil) }

// PlayContext starts contextURI (an album, a playlist, an artist or Liked Songs, the last to
// verify against the real service): the track or episode offsetURI inside it, or, when offsetURI
// is "", the context from its start. A deviceID makes it start on that device, which works with
// no playback session; "" plays on the active device. A positionMS of 0 is left out of the body.
func (a *webAPI) PlayContext(
	ctx context.Context,
	contextURI, offsetURI, deviceID string,
	positionMS int64,
) error {
	type offset struct {
		URI string `json:"uri"`
	}
	body := struct {
		ContextURI string  `json:"context_uri"`
		Offset     *offset `json:"offset,omitempty"`
		PositionMS int64   `json:"position_ms,omitempty"`
	}{ContextURI: contextURI, PositionMS: positionMS}
	if offsetURI != "" {
		body.Offset = &offset{URI: offsetURI}
	}
	return a.play(ctx, body, deviceID)
}

// PlayTracks plays the tracks uris in order, with no context, on deviceID or, when it is "", on the
// active device.
func (a *webAPI) PlayTracks(ctx context.Context, uris []string, deviceID string, positionMS int64) error {
	body := struct {
		URIs       []string `json:"uris"`
		PositionMS int64    `json:"position_ms,omitempty"`
	}{URIs: uris, PositionMS: positionMS}
	return a.play(ctx, body, deviceID)
}

func (a *webAPI) play(ctx context.Context, body any, deviceID string) error {
	var q url.Values
	if deviceID != "" {
		q = url.Values{"device_id": {deviceID}}
	}
	_, err := a.do(ctx, http.MethodPut, "/me/player/play", q, body, nil)
	return err
}

// Pause pauses the playback.
func (a *webAPI) Pause(ctx context.Context) error {
	return a.setting(ctx, "pause", nil)
}

// Next skips to the next track.
func (a *webAPI) Next(ctx context.Context) error { return a.command(ctx, http.MethodPost, "next", nil) }

// Previous skips to the previous track.
func (a *webAPI) Previous(ctx context.Context) error {
	return a.command(ctx, http.MethodPost, "previous", nil)
}

// Seek moves to ms into the track.
func (a *webAPI) Seek(ctx context.Context, ms int64) error {
	return a.setting(ctx, "seek", url.Values{"position_ms": {strconv.FormatInt(ms, 10)}})
}

// Volume sets the active device's volume, 0 to 100.
func (a *webAPI) Volume(ctx context.Context, pct int) error {
	return a.setting(ctx, "volume", url.Values{"volume_percent": {strconv.Itoa(pct)}})
}

// Shuffle turns shuffle on or off.
func (a *webAPI) Shuffle(ctx context.Context, on bool) error {
	return a.setting(ctx, "shuffle", url.Values{"state": {strconv.FormatBool(on)}})
}

// Repeat sets the repeat mode: off, context or track.
func (a *webAPI) Repeat(ctx context.Context, mode string) error {
	return a.setting(ctx, "repeat", url.Values{"state": {mode}})
}

func (a *webAPI) command(ctx context.Context, method, action string, q url.Values) error {
	_, err := a.do(ctx, method, "/me/player/"+action, q, nil, nil)
	return err
}

// setting is command, with PUT, for an action that sets the playback to a state, so sending it twice does no
// harm: after a server error, or a request that didn't get through, it is sent once more. A skip
// is never sent again, since the first may have been taken.
func (a *webAPI) setting(ctx context.Context, action string, q url.Values) error {
	err := a.command(ctx, http.MethodPut, action, q)
	if !passing(ctx, err) {
		return err
	}
	log.Debug().Err(err).Str("action", action).Msg("spotify: sending the command again")
	t := time.NewTimer(settingRetry)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return err
	case <-t.C:
	}
	return a.command(ctx, http.MethodPut, action, q)
}

// passing says whether err may pass on a second try: a 5xx answer, or a request that didn't get
// through. Refusals, a 429 and a lost sign-in won't.
func passing(ctx context.Context, err error) bool {
	if err == nil || ctx.Err() != nil {
		return false
	}
	if se, ok := errors.AsType[*statusError](err); ok {
		return se.status >= http.StatusInternalServerError
	}
	var rl *RateLimitError
	var pe *PlayerError
	return !errors.Is(err, ErrDisconnected) && !errors.Is(err, ErrForbidden) &&
		!errors.As(err, &rl) && !errors.As(err, &pe)
}

// do sends a request and decodes a 2xx answer with a body into out. It returns the status of a
// 2xx answer, and otherwise ErrDisconnected (dropping the token), ErrForbidden, a *RateLimitError, a
// *PlayerError or another error.
func (a *webAPI) do(ctx context.Context, method, path string, q url.Values, body, out any) (int, error) {
	if body == nil {
		return a.send(ctx, method, path, q, "", nil, out)
	}
	b, err := json.Marshal(body)
	if err != nil {
		return 0, err
	}
	return a.send(ctx, method, path, q, "application/json", b, out)
}

// send is do with a body already encoded as contentType; a nil body sends none.
func (a *webAPI) send(
	ctx context.Context,
	method, path string,
	q url.Values,
	contentType string,
	body []byte,
	out any,
) (int, error) {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	u := a.base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return 0, err
	}
	if body != nil {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return 0, a.transportError(err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch s := resp.StatusCode; {
	case s >= 200 && s < 300:
		// An empty body, as a 204 or Spotify's 200 for a library change has, leaves out as it was.
		if out != nil {
			if err := json.NewDecoder(io.LimitReader(resp.Body, maxAnswer)).
				Decode(out); err != nil &&
				!errors.Is(err, io.EOF) {
				return 0, fmt.Errorf("spotify: %s %s: %w", method, path, err)
			}
		}
		return s, nil
	case s == http.StatusUnauthorized:
		log.Warn().Str("path", path).Msg("spotify: the token was refused, disconnecting")
		a.drop()
		return 0, ErrDisconnected
	case s == http.StatusTooManyRequests:
		return 0, &RateLimitError{RetryAfter: retryAfter(resp.Header.Get("Retry-After"))}
	}
	return 0, apiError(method, path, resp)
}

// transportError turns a failed request into ErrDisconnected when the token can't be refreshed
// any more, dropping it, or when the sign-in was replaced while the request was under way.
func (a *webAPI) transportError(err error) error {
	var re *oauth2.RetrieveError
	switch {
	case errors.As(err, &re) && re.ErrorCode == "invalid_grant":
		log.Warn().Msg("spotify: the refresh token was refused, disconnecting")
		a.drop()
		return ErrDisconnected
	case errors.Is(err, ErrDisconnected):
		return ErrDisconnected
	}
	return err
}

// apiError reads a 4xx or 5xx answer. A 403 or 404 with a player reason other than
// PREMIUM_REQUIRED is about the playback; other 403s are about the account.
func apiError(method, path string, resp *http.Response) error {
	var body struct {
		Error struct {
			Message string `json:"message"`
			Reason  string `json:"reason"`
		} `json:"error"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, maxAnswer)).Decode(&body)
	reason := body.Error.Reason
	if resp.StatusCode == http.StatusForbidden {
		log.Warn().Str("method", method).Str("path", path).Str("reason", reason).
			Str("message", body.Error.Message).Msg("spotify: Web API refused the request")
	}
	switch {
	case resp.StatusCode == http.StatusForbidden && (reason == "" || reason == "PREMIUM_REQUIRED"):
		return ErrForbidden
	case (resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusNotFound) && reason != "":
		return &PlayerError{Reason: reason, Message: body.Error.Message}
	}
	return &statusError{method: method, path: path, status: resp.StatusCode}
}

// statusError is a failed answer that names no playback reason.
type statusError struct {
	method, path string
	status       int
}

func (e *statusError) Error() string {
	return fmt.Sprintf("spotify: %s %s: status %d", e.method, e.path, e.status)
}

// retryAfter reads Retry-After in seconds.
func retryAfter(v string) time.Duration {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n <= 0 {
		return defaultRetryAfter
	}
	return time.Duration(n) * time.Second
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
