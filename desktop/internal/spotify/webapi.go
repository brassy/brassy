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
