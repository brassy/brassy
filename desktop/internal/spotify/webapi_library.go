package spotify

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
)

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
