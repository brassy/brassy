package spotify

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
