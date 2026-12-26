package spotify

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

// The persisted artist query, from Mystify as the Home's; Spotify answered it on 2026-12-26.
const (
	artistHash    = "eafb1620d783ece118e72fbfede2b0064483e029d3c1aafafa1c2de0e25a89e7"
	artistHashEnv = "BRASSY_SPOTIFY_ARTIST_HASH"
)

// artistPageView is GET /desktop/spotify/artist-page: what the Web API doesn't give of an artist.
// Unavailable is as in madeForYouView.
type artistPageView struct {
	Unavailable string `json:"unavailable"`
	artistPage
}

type artistPage struct {
	Tracks []Track `json:"tracks"`
	// Playlists are the artist's own; Featuring are others', mostly Spotify's, with its songs.
	Playlists []PlaylistSummary `json:"playlists"`
	Featuring []PlaylistSummary `json:"featuring"`
	Related   []ArtistSummary   `json:"related"`
}

// serveArtistPage answers the page of the artist ?id= names, always with a 200 unless the id is
// bad. It is apart from serveContext, which the home asks for each recently played artist.
func (s *Service) serveArtistPage(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if !base62(id) {
		http.Error(w, "id must be an artist's id", http.StatusBadRequest)
		return
	}
	uri := "spotify:artist:" + id
	page, unavailable := askPrivate(r.Context(), s, uri,
		func(ctx context.Context, addr, token string) (artistPage, error) {
			return fetchArtistPage(ctx, addr, token, uri)
		})
	if unavailable != "" {
		page = artistPage{
			Tracks: []Track{}, Playlists: []PlaylistSummary{}, Featuring: []PlaylistSummary{},
			Related: []ArtistSummary{},
		}
	}
	writeJSON(w, http.StatusOK, artistPageView{Unavailable: unavailable, artistPage: page})
}

// privateArtist is the part of an artist answer the app reads. Each list is decoded alone, so one
// of another shape is left out without losing the rest.
type privateArtist struct {
	Profile struct {
		Name        string          `json:"name"`
		PlaylistsV2 json.RawMessage `json:"playlistsV2"`
	} `json:"profile"`
	Discography struct {
		TopTracks json.RawMessage `json:"topTracks"`
	} `json:"discography"`
	RelatedContent struct {
		FeaturingV2    json.RawMessage `json:"featuringV2"`
		RelatedArtists json.RawMessage `json:"relatedArtists"`
	} `json:"relatedContent"`
}

func fetchArtistPage(ctx context.Context, addr, token, uri string) (page artistPage, err error) {
	var data struct {
		ArtistUnion *privateArtist `json:"artistUnion"`
	}
	err = queryPrivate(ctx, addr, token, privateQuery{
		name: "queryArtistOverview", hash: artistHash, hashEnv: artistHashEnv,
		variables: map[string]any{
			"uri":                       uri,
			"locale":                    "",
			"preReleaseV2":              false,
			"includeMusicVideoPreviews": false,
		},
	}, &data)
	if err != nil {
		return page, err
	}
	a := data.ArtistUnion
	if a == nil {
		return page, errors.New("the answer has no artist")
	}
	return artistPage{
		Tracks:    privateList(a.Discography.TopTracks, a.topTrack(uri)),
		Playlists: privateList(a.Profile.PlaylistsV2, artistPlaylist),
		Featuring: privateList(a.RelatedContent.FeaturingV2, artistPlaylist),
		Related:   privateList(a.RelatedContent.RelatedArtists, relatedArtist),
	}, nil
}

// privateList reads the items of list, leaving out those read returns nil for. It is never nil.
func privateList[T any](list json.RawMessage, read func(json.RawMessage) *T) []T {
	out := []T{}
	var l struct {
		Items []json.RawMessage `json:"items"`
	}
	if json.Unmarshal(list, &l) != nil {
		return out
	}
	for _, it := range l.Items {
		if v := read(it); v != nil {
			out = append(out, *v)
		}
	}
	return out
}

// topTrack reads a popular track of the artist uri, whom it names when it names no artist.
func (a *privateArtist) topTrack(uri string) func(json.RawMessage) *Track {
	return func(item json.RawMessage) *Track {
		var it struct {
			Track *privateTrack `json:"track"`
		}
		if json.Unmarshal(item, &it) != nil || it.Track == nil {
			return nil
		}
		it.Track.Typename = cmp.Or(it.Track.Typename, "Track")
		t := it.Track.track()
		if t != nil && len(t.Artists) == 0 {
			t.Artists, t.ArtistURIs = []string{a.Profile.Name}, []string{uri}
		}
		return t
	}
}

func artistPlaylist(item json.RawMessage) *PlaylistSummary {
	var it struct {
		Data json.RawMessage `json:"data"`
	}
	if json.Unmarshal(item, &it) != nil {
		return nil
	}
	p := playlistCard(it.Data)
	if p != nil {
		p.SpotifyOwned = p.Owner == "Spotify"
	}
	return p
}

func relatedArtist(item json.RawMessage) *ArtistSummary {
	var it struct {
		URI     string `json:"uri"`
		Profile struct {
			Name string `json:"name"`
		} `json:"profile"`
		Visuals struct {
			AvatarImage struct {
				Sources []apiImage `json:"sources"`
			} `json:"avatarImage"`
		} `json:"visuals"`
	}
	if json.Unmarshal(item, &it) != nil {
		return nil
	}
	id, ok := strings.CutPrefix(it.URI, "spotify:artist:")
	if !ok || !base62(id) || it.Profile.Name == "" {
		return nil
	}
	return &ArtistSummary{
		URI: it.URI, Name: it.Profile.Name, CoverURL: widest(it.Visuals.AvatarImage.Sources),
		URL: "https://open.spotify.com/artist/" + id,
	}
}
