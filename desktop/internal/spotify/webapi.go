package spotify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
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
	URI        string   `json:"uri"`
	Name       string   `json:"name"`
	Artists    []string `json:"artists"`
	Album      string   `json:"album"`
	CoverURL   string   `json:"coverUrl"`
	DurationMS int64    `json:"durationMs"`
	// URL opens the item on open.spotify.com.
	URL string `json:"url"`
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
	Name string `json:"name"`
}

type apiImage struct {
	URL string `json:"url"`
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
	ExternalURLs map[string]string `json:"external_urls"`
	Artists      []struct {
		Name string `json:"name"`
	} `json:"artists"`
	Album *struct {
		Name   string     `json:"name"`
		Images []apiImage `json:"images"`
	} `json:"album"`
	// An episode has its show and its own images.
	Show *struct {
		Name string `json:"name"`
	} `json:"show"`
	Images []apiImage `json:"images"`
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
	if _, err := a.do(ctx, http.MethodGet, "/me/player/queue", url.Values{"additional_types": {"track,episode"}}, nil, &q); err != nil {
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

func (it *apiItem) track() *Track {
	t := &Track{URI: it.URI, Name: it.Name, DurationMS: it.DurationMS, URL: openURL(it.ExternalURLs["spotify"])}
	for _, a := range it.Artists {
		t.Artists = append(t.Artists, a.Name)
	}
	images := it.Images
	if it.Album != nil {
		t.Album = it.Album.Name
		images = it.Album.Images
	}
	if it.Show != nil {
		t.Album = it.Show.Name
		if len(t.Artists) == 0 {
			t.Artists = []string{it.Show.Name}
		}
	}
	// Spotify lists the widest image first.
	if len(images) > 0 {
		t.CoverURL = images[0].URL
	}
	return t
}

// openURL passes on a link to open.spotify.com, and nothing else the page would open.
func openURL(u string) string {
	if strings.HasPrefix(u, "https://open.spotify.com/") {
		return u
	}
	return ""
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

// Me returns the signed-in account's name: its display name, or its id when it has none.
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
	return &User{Name: name}, nil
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

// Play resumes the playback.
func (a *webAPI) Play(ctx context.Context) error { return a.command(ctx, http.MethodPut, "play", nil) }

// Pause pauses the playback.
func (a *webAPI) Pause(ctx context.Context) error {
	return a.command(ctx, http.MethodPut, "pause", nil)
}

// Next skips to the next track.
func (a *webAPI) Next(ctx context.Context) error { return a.command(ctx, http.MethodPost, "next", nil) }

// Previous skips to the previous track.
func (a *webAPI) Previous(ctx context.Context) error {
	return a.command(ctx, http.MethodPost, "previous", nil)
}

// Seek moves to ms into the track.
func (a *webAPI) Seek(ctx context.Context, ms int64) error {
	return a.command(ctx, http.MethodPut, "seek", url.Values{"position_ms": {strconv.FormatInt(ms, 10)}})
}

// Volume sets the active device's volume, 0 to 100.
func (a *webAPI) Volume(ctx context.Context, pct int) error {
	return a.command(ctx, http.MethodPut, "volume", url.Values{"volume_percent": {strconv.Itoa(pct)}})
}

// Shuffle turns shuffle on or off.
func (a *webAPI) Shuffle(ctx context.Context, on bool) error {
	return a.command(ctx, http.MethodPut, "shuffle", url.Values{"state": {strconv.FormatBool(on)}})
}

// Repeat sets the repeat mode: off, context or track.
func (a *webAPI) Repeat(ctx context.Context, mode string) error {
	return a.command(ctx, http.MethodPut, "repeat", url.Values{"state": {mode}})
}

func (a *webAPI) command(ctx context.Context, method, action string, q url.Values) error {
	_, err := a.do(ctx, method, "/me/player/"+action, q, nil, nil)
	return err
}

// do sends a request and decodes a 200 answer into out. It returns the status of a 2xx answer,
// and otherwise ErrDisconnected (dropping the token), ErrForbidden, a *RateLimitError, a
// *PlayerError or another error.
func (a *webAPI) do(ctx context.Context, method, path string, q url.Values, body, out any) (int, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		rd = bytes.NewReader(b)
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
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return 0, a.transportError(err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch s := resp.StatusCode; {
	case s == http.StatusOK && out != nil:
		if err := json.NewDecoder(io.LimitReader(resp.Body, maxAnswer)).Decode(out); err != nil {
			return 0, fmt.Errorf("spotify: %s %s: %w", method, path, err)
		}
		return s, nil
	case s >= 200 && s < 300:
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
	switch {
	case resp.StatusCode == http.StatusForbidden && (reason == "" || reason == "PREMIUM_REQUIRED"):
		return ErrForbidden
	case (resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusNotFound) && reason != "":
		return &PlayerError{Reason: reason, Message: body.Error.Message}
	}
	return fmt.Errorf("spotify: %s %s: status %d", method, path, resp.StatusCode)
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
