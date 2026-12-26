package spotify

import (
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

const mixURI = "spotify:playlist:0000000000000000000002"

// refusedPlaylist answers a playlist as the Web API does for one the account doesn't own, and the
// private API's requests with private.
func refusedPlaylist(private http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/private":
			private(w, r)
		default:
			answer(http.StatusNotFound, `{"error":{"status":404,"message":"Resource not found"}}`)(w, r)
		}
	}
}

func getMix(t *testing.T, s *Service) PlayingContext {
	t.Helper()
	r := call(t, s, http.MethodGet, "/desktop/spotify/context?uri="+mixURI, "")
	if r.status != http.StatusOK {
		t.Fatalf("status %d %s, want 200", r.status, r.body)
	}
	var pc PlayingContext
	decode(t, r, &pc)
	return pc
}

func privatePage(total int, items ...string) string {
	return fmt.Sprintf(`{"data":{"playlistV2":{"__typename":"Playlist","name":"Test Mix",
		"ownerV2":{"data":{"name":"Spotify"}},
		"images":{"items":[{"sources":[{"url":"https://img.test/mix","width":640}]}]},
		"content":{"totalCount":%d,"items":[%s]}}}}`, total, strings.Join(items, ","))
}

func privateItem(id string) string {
	return `{"itemV2":{"data":{"__typename":"Track","uri":"spotify:track:` + id + `","name":"Track ` + id + `",
		"trackDuration":{"totalMilliseconds":1000},
		"artists":{"items":[{"uri":"spotify:artist:a","profile":{"name":"Band"}}]},
		"albumOfTrack":{"uri":"spotify:album:b","name":"Album",
			"coverArt":{"sources":[{"url":"https://img.test/s","width":64},{"url":"https://img.test/l","width":300}]}}}}}`
}

func TestRefusedPlaylistFromThePrivateAPI(t *testing.T) {
	t.Setenv(playlistHashEnv, "")
	var pages atomic.Int32
	api := newFakeSpotify(t, refusedPlaylist(func(w http.ResponseWriter, r *http.Request) {
		body := privatePage(
			4,
			privateItem("1"),
			`{"itemV2":{"data":{"__typename":"Episode","uri":"spotify:episode:9"}}}`,
		)
		if pages.Add(1) > 1 {
			body = privatePage(4, privateItem("2"), `{"itemV2":{}}`)
		}
		answer(http.StatusOK, body)(w, r)
	}))
	track := func(id string) Track {
		return Track{
			URI: "spotify:track:" + id, Name: "Track " + id, Artists: []string{"Band"},
			ArtistURIs: []string{"spotify:artist:a"}, Album: "Album", AlbumURI: "spotify:album:b",
			CoverURL: "https://img.test/l", DurationMS: 1000, URL: "https://open.spotify.com/track/" + id,
		}
	}
	got := getMix(t, newPrivateService(t, true, api))
	want := PlayingContext{
		URI: mixURI, Type: "playlist", Name: "Test Mix", Owner: "Spotify",
		CoverURL: "https://img.test/mix", Total: 4, Tracks: []Track{track("1"), track("2")},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}

	calls := privateCalls(api)
	if len(calls) != 2 {
		t.Fatalf("%d private calls, want 2", len(calls))
	}
	for i, vars := range []string{`"limit":500,"offset":0`, `"limit":498,"offset":2`} {
		c := calls[i]
		if c.auth != "Bearer private-access-0" {
			t.Errorf("call %d: sent %q, want the private token", i, c.auth)
		}
		for _, part := range []string{
			`"operationName":"fetchPlaylist"`, `"sha256Hash":"` + playlistHash + `"`, `"uri":"` + mixURI + `"`, vars,
		} {
			if !strings.Contains(c.body, part) {
				t.Errorf("call %d: body %s, want %s", i, c.body, part)
			}
		}
	}
}

func TestPrivatePlaylistStopsAtTheCap(t *testing.T) {
	items := make([]string, maxContextTracks)
	for i := range items {
		items[i] = privateItem(fmt.Sprint(i))
	}
	api := newFakeSpotify(t, refusedPlaylist(answer(http.StatusOK, privatePage(1200, items...))))
	got := getMix(t, newPrivateService(t, true, api))
	if len(got.Tracks) != maxContextTracks || got.Total != 1200 || len(privateCalls(api)) != 1 {
		t.Errorf("%d tracks of %d in %d calls, want %d of 1200 in one", len(got.Tracks), got.Total,
			len(privateCalls(api)), maxContextTracks)
	}
}

// Whatever the private API answers, the page keeps what the Web API's refusal gives it.
func TestPrivatePlaylistFailures(t *testing.T) {
	var pages atomic.Int32
	for name, private := range map[string]http.HandlerFunc{
		"refused":     answer(http.StatusForbidden, ``),
		"stale hash":  answer(http.StatusOK, `{"errors":[{"message":"PersistedQueryNotFound"}]}`),
		"no playlist": answer(http.StatusOK, `{"data":{"playlistV2":{"__typename":"NotFound"}}}`),
		"a later page fails": func(w http.ResponseWriter, r *http.Request) {
			if pages.Add(1) == 1 {
				answer(http.StatusOK, privatePage(2, privateItem("1")))(w, r)
				return
			}
			answer(http.StatusInternalServerError, ``)(w, r)
		},
	} {
		t.Run(name, func(t *testing.T) {
			api := newFakeSpotify(t, refusedPlaylist(private))
			got := getMix(t, newPrivateService(t, true, api))
			if got.Tracks != nil || got.Unavailable != UnavailableRestricted {
				t.Errorf("got %+v, want no tracks and restricted", got)
			}
			if len(privateCalls(api)) == 0 {
				t.Error("the private API wasn't asked")
			}
		})
	}
}

func TestPrivatePlaylistNotAsked(t *testing.T) {
	private := answer(http.StatusOK, privatePage(1, privateItem("1")))
	listed := func(w http.ResponseWriter, r *http.Request) {
		answer(http.StatusOK, `{"name":"Own","items":[]}`)(w, r)
	}
	for _, tc := range []struct {
		name, scopes, want string
		on                 bool
		handler            http.HandlerFunc
	}{
		{"switched off", strings.Join(scopes, " "), UnavailableRestricted, false, refusedPlaylist(private)},
		{"a scope is missing", "user-read-playback-state", UnavailableReconnect, true, refusedPlaylist(private)},
		{"the Web API lists it", strings.Join(scopes, " "), "", true, func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/items") {
				listed(w, r)
				return
			}
			answer(http.StatusOK, `{"name":"Own","items":{"total":0}}`)(w, r)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := newFakeSpotify(t, tc.handler)
			s := newPrivateService(t, tc.on, api)
			s.mu.Lock()
			s.settings.Account.Scopes = tc.scopes
			s.mu.Unlock()
			if got := getMix(t, s); got.Unavailable != tc.want {
				t.Errorf("got %+v, want unavailable %q", got, tc.want)
			}
			if calls := privateCalls(api); len(calls) != 0 {
				t.Errorf("sent %+v, want nothing", calls)
			}
		})
	}
}
