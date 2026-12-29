package spotify

import (
	"net/http"
	"reflect"
	"strings"
	"testing"
)

const artistPagePath = "/desktop/spotify/artist-page?id=0000000000000000000007"

func getArtistPage(t *testing.T, s *Service) artistPageView {
	t.Helper()
	r := call(t, s, http.MethodGet, artistPagePath, "")
	if r.status != http.StatusOK {
		t.Fatalf("status %d %s, want 200", r.status, r.body)
	}
	var v artistPageView
	decode(t, r, &v)
	if strings.Contains(r.body, "null") {
		t.Errorf("got %s, want no null list", r.body)
	}
	return v
}

func TestArtistPage(t *testing.T) {
	t.Setenv(artistHashEnv, "")
	api := newFakeSpotify(
		t,
		answer(http.StatusOK, `{"data":{"artistUnion":{"profile":{"name":"Band","playlistsV2":{"items":[{"data":{
			"__typename":"Playlist","uri":"spotify:playlist:p1","name":"Picks","ownerV2":{"data":{"name":"Band"}},
			"images":{"items":[{"sources":[{"url":"https://img.test/p1"}]}]}}}]}},
		"discography":{"topTracks":{"items":[
			{"track":{"uri":"spotify:track:1","name":"One","duration":{"totalMilliseconds":1000},
				"contentRating":{"label":"EXPLICIT"},
				"artists":{"items":[{"uri":"spotify:artist:a","profile":{"name":"Guest"}}]},
				"albumOfTrack":{"uri":"spotify:album:b","coverArt":{"sources":[{"url":"https://img.test/s"}]}}}},
			{"track":{"uri":"spotify:track:2","name":"Two","duration":{"totalMilliseconds":2000}}},
			{"track":null}
		]}},
		"relatedContent":{
			"featuringV2":{"items":[{"data":{"__typename":"Playlist","uri":"spotify:playlist:p2","name":"This Is Band",
				"ownerV2":{"data":{"name":"Spotify"}}}},{"data":{"__typename":"NotFound"}}]},
			"relatedArtists":{"items":[{"uri":"spotify:artist:c","profile":{"name":"Other"},
				"visuals":{"avatarImage":{"sources":[{"url":"https://img.test/c","width":160}]}}},{"uri":""}]}
		}}}}`),
	)
	s := newPrivateService(t, true, api)
	want := artistPageView{Tracks: []Track{
		{
			URI: "spotify:track:1", Name: "One", Artists: []string{"Guest"},
			ArtistURIs: []string{"spotify:artist:a"}, AlbumURI: "spotify:album:b",
			CoverURL: "https://img.test/s", DurationMS: 1000, Explicit: true,
			URL: "https://open.spotify.com/track/1",
		},
		{
			URI: "spotify:track:2", Name: "Two", Artists: []string{"Band"},
			ArtistURIs: []string{"spotify:artist:0000000000000000000007"}, DurationMS: 2000,
			URL: "https://open.spotify.com/track/2",
		},
	}, Playlists: []PlaylistSummary{
		{URI: "spotify:playlist:p1", Name: "Picks", Owner: "Band", CoverURL: "https://img.test/p1"},
	}, Featuring: []PlaylistSummary{
		{URI: "spotify:playlist:p2", Name: "This Is Band", Owner: "Spotify", SpotifyOwned: true},
	}, Related: []ArtistSummary{
		{
			URI:      "spotify:artist:c",
			Name:     "Other",
			CoverURL: "https://img.test/c",
			URL:      "https://open.spotify.com/artist/c",
		},
	}}
	for range 2 {
		if got := getArtistPage(t, s); !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v\nwant %+v", got, want)
		}
	}
	calls := privateCalls(api)
	if len(calls) != 1 {
		t.Fatalf("%d private calls, want one for both requests", len(calls))
	}
	for _, part := range []string{
		`"operationName":"queryArtistOverview"`, `"sha256Hash":"` + artistHash + `"`,
		`"uri":"spotify:artist:0000000000000000000007"`,
	} {
		if !strings.Contains(calls[0].body, part) {
			t.Errorf("body %s, want %s", calls[0].body, part)
		}
	}
}

func TestArtistPageKeepsTheListsItCanRead(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusOK, `{"data":{"artistUnion":{"profile":{"name":"Band","playlistsV2":[]},
		"discography":{"topTracks":{"items":[{"track":{"uri":"spotify:track:1","name":"One"}}]}},
		"relatedContent":{"relatedArtists":"moved"}}}}`))
	got := getArtistPage(t, newPrivateService(t, true, api))
	if got.Unavailable != "" || len(got.Tracks) != 1 || len(got.Playlists)+len(got.Featuring)+len(got.Related) != 0 {
		t.Errorf("got %+v, want the track alone", got)
	}
}

func TestArtistPageUnavailable(t *testing.T) {
	for _, tc := range []struct {
		name, body, want string
		on               bool
		calls            int
	}{
		{"switched off", `{}`, privateOff, false, 0},
		{"no artist", `{"data":{"artistUnion":null}}`, privateFailed, true, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := newFakeSpotify(t, answer(http.StatusOK, tc.body))
			got := getArtistPage(t, newPrivateService(t, tc.on, api))
			if got.Unavailable != tc.want || len(got.Tracks) != 0 {
				t.Errorf("got %+v, want %q and no tracks", got, tc.want)
			}
			if n := len(privateCalls(api)); n != tc.calls {
				t.Errorf("%d private calls, want %d", n, tc.calls)
			}
		})
	}
}

func TestArtistPageRefusesBadID(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusOK, `{}`))
	s := newPrivateService(t, true, api)
	if r := call(t, s, http.MethodGet, "/desktop/spotify/artist-page?id=../me", ""); r.status != http.StatusBadRequest {
		t.Errorf("status %d, want 400", r.status)
	}
}

// The home asks for the context of each recently played artist, for its name and image.
func TestArtistContextSendsNothingPrivate(t *testing.T) {
	api := newFakeSpotify(t, answer(http.StatusOK, `{"name":"Band"}`))
	s := newPrivateService(t, true, api)
	call(t, s, http.MethodGet, "/desktop/spotify/context?uri=spotify:artist:0000000000000000000007", "")
	if calls := privateCalls(api); len(calls) != 0 {
		t.Errorf("sent %+v, want nothing", calls)
	}
}
