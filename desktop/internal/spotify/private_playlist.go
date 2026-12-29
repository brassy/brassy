package spotify

import (
	"cmp"
	"context"
	"errors"
	"strings"
)

// The persisted playlist query, from Mystify as the Home's; Spotify answered it on 2026-12-26.
const (
	playlistHash    = "9d10e82a075b6d371a5a8161fc8b1b802ca55971d52bb79d127a0251a432c57e"
	playlistHashEnv = "BRASSY_SPOTIFY_PLAYLIST_HASH"
	// maxPlaylistPages caps the requests for one playlist, should Spotify send short pages.
	maxPlaylistPages = 5
)

// privatePlaylistPage is the part of a playlist answer the app reads.
type privatePlaylistPage struct {
	privatePlaylist
	Content struct {
		TotalCount int `json:"totalCount"`
		Items      []struct {
			ItemV2 struct {
				Data *privateTrack `json:"data"`
			} `json:"itemV2"`
		} `json:"items"`
	} `json:"content"`
}

// privateTrack is a track of a playlist, which has a TrackDuration, or of an artist, which has a
// Duration.
type privateTrack struct {
	Typename      string          `json:"__typename"`
	URI           string          `json:"uri"`
	Name          string          `json:"name"`
	TrackDuration privateDuration `json:"trackDuration"`
	Duration      privateDuration `json:"duration"`
	ContentRating struct {
		Label string `json:"label"`
	} `json:"contentRating"`
	Artists struct {
		Items []struct {
			URI     string `json:"uri"`
			Profile struct {
				Name string `json:"name"`
			} `json:"profile"`
		} `json:"items"`
	} `json:"artists"`
	AlbumOfTrack struct {
		URI      string `json:"uri"`
		Name     string `json:"name"`
		CoverArt struct {
			Sources []apiImage `json:"sources"`
		} `json:"coverArt"`
	} `json:"albumOfTrack"`
}

type privateDuration struct {
	TotalMilliseconds int64 `json:"totalMilliseconds"`
}

func (t *privateTrack) track() *Track {
	id, ok := strings.CutPrefix(t.URI, "spotify:track:")
	if t.Typename != "Track" || !ok || !base62(id) {
		return nil
	}
	out := &Track{
		URI:      t.URI,
		Name:     t.Name,
		Album:    t.AlbumOfTrack.Name,
		AlbumURI: t.AlbumOfTrack.URI,
		CoverURL: widest(
			t.AlbumOfTrack.CoverArt.Sources,
		),
		DurationMS: cmp.Or(t.TrackDuration, t.Duration).TotalMilliseconds,
		Explicit:   t.ContentRating.Label == "EXPLICIT",
		URL:        "https://open.spotify.com/track/" + id,
	}
	for _, a := range t.Artists.Items {
		out.Artists = append(out.Artists, a.Profile.Name)
		out.ArtistURIs = append(out.ArtistURIs, a.URI)
	}
	return out
}

// fillPrivatePlaylist lists the tracks of a playlist the Web API refused, from the private API. Any
// failure leaves pc as it is. Complete stays false, since the items that aren't tracks are skipped.
func (s *Service) fillPrivatePlaylist(ctx context.Context, pc *PlayingContext) {
	pl, unavailable := askPrivate(ctx, s, pc.URI,
		func(ctx context.Context, addr, token string) (*privateTracks, error) {
			return fetchPrivatePlaylist(ctx, addr, token, pc.URI)
		})
	if unavailable != "" {
		return
	}
	pc.Name = cmp.Or(pc.Name, pl.name)
	pc.Owner = cmp.Or(pc.Owner, pl.owner)
	pc.CoverURL = cmp.Or(pc.CoverURL, pl.coverURL)
	pc.Total, pc.Tracks, pc.Unavailable = pl.total, pl.tracks, ""
}

// privateTracks is a playlist with the tracks among its first maxContextTracks items, or fewer
// when they take more than maxPlaylistPages.
type privateTracks struct {
	name, owner, coverURL string
	total                 int
	tracks                []Track
}

func fetchPrivatePlaylist(ctx context.Context, addr, token, uri string) (*privateTracks, error) {
	out := &privateTracks{tracks: []Track{}}
	offset := 0
	for n := range maxPlaylistPages {
		var data struct {
			PlaylistV2 *privatePlaylistPage `json:"playlistV2"`
		}
		err := queryPrivate(ctx, addr, token, privateQuery{
			name: "fetchPlaylist", hash: playlistHash, hashEnv: playlistHashEnv,
			variables: map[string]any{
				"uri":                            uri,
				"offset":                         offset,
				"limit":                          maxContextTracks - offset,
				"enableWatchFeedEntrypoint":      false,
				"includeEpisodeContentRatingsV2": false,
			},
		}, &data)
		if err != nil {
			return nil, err
		}
		page := data.PlaylistV2
		if page == nil || page.Typename != "Playlist" {
			return nil, errors.New("the answer has no playlist")
		}
		if n == 0 {
			out.name, out.owner, out.coverURL = page.Name, page.OwnerV2.Data.Name, page.cover()
			out.total = page.Content.TotalCount
		}
		for _, it := range page.Content.Items {
			if it.ItemV2.Data == nil {
				continue
			}
			if t := it.ItemV2.Data.track(); t != nil {
				out.tracks = append(out.tracks, *t)
			}
		}
		offset += len(page.Content.Items)
		if len(page.Content.Items) == 0 || offset >= min(out.total, maxContextTracks) {
			break
		}
	}
	return out, nil
}
