package spotify

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/rs/zerolog/log"
	"golang.org/x/oauth2"
)

// The private Pathfinder API behind Spotify's own apps, which is undocumented and may change or
// refuse the app at any time. The request's facts come from Mystify (MIT),
// github.com/Angelydapeely56/Mystify at 9c5495a.
const (
	privateAPI = "https://api-partner.spotify.com/pathfinder/v2/query"
	// homeHash names the persisted home query; homeHashEnv replaces it when Spotify retires it.
	homeHash    = "b15801631eddd11480e2ffff75f2e7e68678c3f2fa4e9893829ee6b7dff1ff0b"
	homeHashEnv = "BRASSY_SPOTIFY_HOME_HASH"
	// spotifyAppVersion is the desktop app the request says it is.
	spotifyAppVersion = "1.3.14.3042"
	// maxPrivateAnswer caps an answer: the Home holds every section with its cards.
	maxPrivateAnswer = 8 << 20
	// maxLoggedMessage caps what is logged of an error answer.
	maxLoggedMessage = 500
)

// Why GET /desktop/spotify/made-for-you has no mixes.
const (
	privateOff     = "off"
	privateSignIn  = "signin"
	privateRefused = "refused"
	privateFailed  = "failed"
)

// errPrivateRefused is a 401 or 403 from the private API.
var errPrivateRefused = errors.New("spotify: the private API refused the token")

// madeForYouView is GET /desktop/spotify/made-for-you. Unavailable is empty when Items is what
// Spotify made for the account, possibly nothing.
type madeForYouView struct {
	Unavailable string            `json:"unavailable"`
	Items       []PlaylistSummary `json:"items"`
}

// handlePrivate adds the routes of the private API.
func (s *Service) handlePrivate() {
	s.mux.HandleFunc("GET /desktop/spotify/made-for-you", s.serveMadeForYou)
	s.mux.HandleFunc("GET /desktop/spotify/artist-page", s.serveArtistPage)
	s.mux.HandleFunc("POST /desktop/spotify/private/signin", s.servePrivateSignIn)
	s.mux.HandleFunc("GET /desktop/spotify/private/signin", s.servePrivateStatus)
	s.mux.HandleFunc("DELETE /desktop/spotify/private/account", s.servePrivateSignOut)
}

// serveMadeForYou answers the mixes on the private Home, always with a 200. No answer of the
// private API forgets a sign-in or holds the Web API off.
func (s *Service) serveMadeForYou(w http.ResponseWriter, r *http.Request) {
	items, unavailable := s.madeForYou(r.Context())
	if items == nil {
		items = []PlaylistSummary{}
	}
	writeJSON(w, http.StatusOK, madeForYouView{Unavailable: unavailable, Items: items})
}

func (s *Service) madeForYou(ctx context.Context) (items []PlaylistSummary, unavailable string) {
	home, unavailable := askPrivate(ctx, s, "home", fetchPrivateHome)
	if unavailable != "" {
		return nil, unavailable
	}
	return home.madeForYou(), ""
}

// privateAccess is where the private API is and a token for it, of the sign-in gen.
type privateAccess struct {
	addr, token string
	gen         uint64
}

// privateAccess returns the access to the private API, or why there is none.
func (s *Service) privateAccess() (a privateAccess, unavailable string) {
	s.mu.Lock()
	on := s.settings.PrivateHome
	a.addr, a.gen = s.privateAPI, s.privateGen
	ts, err := s.privateTokenSourceLocked()
	s.mu.Unlock()
	if !on {
		return a, privateOff
	}
	if err != nil {
		return a, privateSignIn
	}
	tok, err := ts.Token()
	if err != nil {
		log.Warn().Err(err).Msg("spotify: no token for the private API")
		var re *oauth2.RetrieveError
		if errors.Is(err, ErrDisconnected) || errors.As(err, &re) && re.ErrorCode == "invalid_grant" {
			return a, privateSignIn
		}
		return a, privateFailed
	}
	a.token = tok.AccessToken
	return a, ""
}

func fetchPrivateHome(ctx context.Context, addr, token string) (*privateHome, error) {
	var data struct {
		Home *privateHome `json:"home"`
	}
	err := queryPrivate(ctx, addr, token, privateQuery{
		name: "home", hash: homeHash, hashEnv: homeHashEnv,
		variables: map[string]any{
			"timeZone":                       timeZone("/etc/localtime"),
			"facet":                          "",
			"sectionItemsLimit":              10,
			"homeEndUserIntegration":         "INTEGRATION_DESKTOP",
			"includeHomeChapterVideoCards":   false,
			"includeEpisodeContentRatingsV2": false,
			"sp_t":                           "",
		},
	}, &data)
	if err != nil {
		return nil, err
	}
	if data.Home == nil {
		return nil, errors.New("the answer has no home")
	}
	return data.Home, nil
}

// privateQuery is a persisted query; the environment variable hashEnv replaces its hash.
type privateQuery struct {
	name, hash, hashEnv string
	variables           map[string]any
}

// queryPrivate sends q with the token and decodes the answer's data into data. Its errors carry
// Spotify's message, never the token.
func queryPrivate(ctx context.Context, addr, token string, q privateQuery, data any) error {
	body, err := json.Marshal(map[string]any{
		"operationName": q.name,
		"variables":     q.variables,
		"extensions": map[string]any{
			"persistedQuery": map[string]any{
				"version":    1,
				"sha256Hash": cmp.Or(strings.TrimSpace(os.Getenv(q.hashEnv)), q.hash),
			},
		},
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, addr, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("App-Platform", "Win32")
	req.Header.Set("Spotify-App-Version", spotifyAppVersion)
	req.Header.Set("User-Agent", "Spotify/"+spotifyAppVersion)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxPrivateAnswer+1))
	if err != nil {
		return err
	}

	var answer struct {
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
		Data any `json:"data"`
	}
	answer.Data = data
	decodeErr := json.Unmarshal(b, &answer)
	if resp.StatusCode != http.StatusOK || len(answer.Errors) > 0 {
		msgs := make([]string, 0, len(answer.Errors))
		for _, e := range answer.Errors {
			msgs = append(msgs, e.Message)
		}
		msg := cmp.Or(strings.Join(msgs, "; "), string(b))
		msg = strings.ReplaceAll(msg, token, "<token>")
		err := fmt.Errorf("status %d: %s", resp.StatusCode, msg[:min(len(msg), maxLoggedMessage)])
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return fmt.Errorf("%w: %w", errPrivateRefused, err)
		}
		if resp.StatusCode == http.StatusTooManyRequests {
			return &RateLimitError{RetryAfter: retryAfter(resp.Header.Get("Retry-After"))}
		}
		return err
	}
	if len(b) > maxPrivateAnswer {
		return fmt.Errorf("the answer is over %d bytes", maxPrivateAnswer)
	}
	if decodeErr != nil {
		return fmt.Errorf("read the answer: %w", decodeErr)
	}
	return nil
}

// privateHome is the part of the Home answer the app reads, in the shape Mystify's parser
// takes; a real answer matched it on 2026-12-26.
type privateHome struct {
	SectionContainer struct {
		Sections struct {
			Items []privateSection `json:"items"`
		} `json:"sections"`
	} `json:"sectionContainer"`
}

type privateSection struct {
	URI  string `json:"uri"`
	Data struct {
		Title struct {
			TransformedLabel   string `json:"transformedLabel"`
			TranslatedBaseText string `json:"translatedBaseText"`
		} `json:"title"`
	} `json:"data"`
	SectionItems struct {
		Items []struct {
			Content struct {
				// Data differs by the card's type, so each card is decoded alone.
				Data json.RawMessage `json:"data"`
			} `json:"content"`
		} `json:"items"`
	} `json:"sectionItems"`
}

func (p *privateSection) title() string {
	return cmp.Or(p.Data.Title.TransformedLabel, p.Data.Title.TranslatedBaseText)
}

type privatePlaylist struct {
	Typename string `json:"__typename"`
	URI      string `json:"uri"`
	Name     string `json:"name"`
	Images   struct {
		Items []struct {
			Sources []apiImage `json:"sources"`
		} `json:"items"`
	} `json:"images"`
	OwnerV2 struct {
		Data struct {
			Name string `json:"name"`
		} `json:"data"`
	} `json:"ownerV2"`
}

// madeForYou returns the playlists of the first section titled "Made for …". The section's URI is
// logged, since a stable one could replace the match on the title.
func (h *privateHome) madeForYou() []PlaylistSummary {
	titles := make([]string, 0, len(h.SectionContainer.Sections.Items))
	for _, sec := range h.SectionContainer.Sections.Items {
		title := sec.title()
		titles = append(titles, title)
		if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(title)), "made for ") {
			continue
		}
		var out []PlaylistSummary
		for _, it := range sec.SectionItems.Items {
			if p := playlistCard(it.Content.Data); p != nil {
				out = append(out, *p)
			}
		}
		log.Debug().Str("title", title).Str("uri", sec.URI).Int("cards", len(sec.SectionItems.Items)).
			Int("playlists", len(out)).Msg("spotify: private Home section")
		return out
	}
	log.Debug().Strs("titles", titles).Msg("spotify: the private Home has no \"Made for\" section")
	return nil
}

// playlistCard reads a card's data, or returns nil for a card of another kind or one Spotify no
// longer has, which has no data or no URI and name.
func playlistCard(data json.RawMessage) *PlaylistSummary {
	var p privatePlaylist
	if err := json.Unmarshal(data, &p); err != nil || p.Typename != "Playlist" || p.URI == "" || p.Name == "" {
		return nil
	}
	return &PlaylistSummary{
		URI: p.URI, Name: p.Name, CoverURL: p.cover(), Owner: p.OwnerV2.Data.Name, SpotifyOwned: true,
	}
}

func (p *privatePlaylist) cover() string {
	if len(p.Images.Items) == 0 {
		return ""
	}
	return widest(p.Images.Items[0].Sources)
}

// timeZone is the system's IANA zone name, which Go doesn't tell: $TZ, else where the localtime
// link points, else UTC.
func timeZone(localtime string) string {
	if tz := os.Getenv("TZ"); tz != "" {
		return tz
	}
	if target, err := os.Readlink(localtime); err == nil {
		if _, zone, ok := strings.Cut(target, "zoneinfo/"); ok && zone != "" {
			return zone
		}
	}
	return "UTC"
}
