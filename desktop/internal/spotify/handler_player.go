package spotify

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
)

// playerRequest is the body of POST /desktop/spotify/player/{action}: the argument the action
// takes, if any.
type playerRequest struct {
	PositionMS *int64 `json:"positionMs"`
	Volume     *int   `json:"volume"`
	Enabled    *bool  `json:"enabled"`
	Mode       string `json:"mode"`
	// ContextURI and OffsetURI make play start OffsetURI inside the context ContextURI; a
	// ContextURI alone plays the context from its start.
	ContextURI string `json:"contextUri"`
	OffsetURI  string `json:"offsetUri"`
	// TrackURI makes play start that track with no context: alone, or followed by NextURIs.
	TrackURI string   `json:"trackUri"`
	NextURIs []string `json:"nextUris"`
	// DeviceID makes a play of a context or a track start on that Spotify Connect device, even
	// when the account has no playback session. A plain play can't take it.
	DeviceID string `json:"deviceId"`
}

// maxNextURIs caps the tracks a play lists after its first.
const maxNextURIs = 99

func notTrackURI(uri string) bool {
	id, ok := strings.CutPrefix(uri, "spotify:track:")
	return !ok || id == ""
}

// play validates the play action's arguments and returns its Web API call.
func (req playerRequest) play() (func(context.Context, *webAPI) error, error) {
	var positionMS int64
	if req.PositionMS != nil {
		if *req.PositionMS < 0 {
			return nil, errors.New("play needs positionMs of 0 or more")
		}
		positionMS = *req.PositionMS
	}
	if len(req.NextURIs) > 0 && req.TrackURI == "" {
		return nil, errors.New("nextUris needs trackUri")
	}
	if req.TrackURI != "" {
		if req.ContextURI != "" || req.OffsetURI != "" {
			return nil, errors.New("play of a track takes neither contextUri nor offsetUri")
		}
		uris := append([]string{req.TrackURI}, req.NextURIs...)
		if len(req.NextURIs) > maxNextURIs || slices.ContainsFunc(uris, notTrackURI) {
			return nil, errors.New("play of a track needs trackUri, and at most 99 nextUris, all spotify:track: URIs")
		}
		deviceID := strings.TrimSpace(req.DeviceID)
		return func(ctx context.Context, a *webAPI) error { return a.PlayTracks(ctx, uris, deviceID, positionMS) }, nil
	}
	if req.ContextURI == "" && req.OffsetURI == "" {
		if req.PositionMS != nil {
			return nil, errors.New("play from a position needs contextUri or trackUri")
		}
		if strings.TrimSpace(req.DeviceID) != "" {
			return nil, errors.New("play on a device needs contextUri or trackUri")
		}
		return func(ctx context.Context, a *webAPI) error { return a.Play(ctx) }, nil
	}
	if !strings.HasPrefix(req.ContextURI, "spotify:") || len(req.ContextURI) == len("spotify:") {
		return nil, errors.New("play in a context needs contextUri, a spotify: URI")
	}
	if req.OffsetURI != "" && !strings.HasPrefix(req.OffsetURI, "spotify:track:") &&
		!strings.HasPrefix(req.OffsetURI, "spotify:episode:") {
		return nil, errors.New("play in a context needs offsetUri, a spotify:track: or spotify:episode: URI")
	}
	contextURI, offsetURI, deviceID := req.ContextURI, req.OffsetURI, strings.TrimSpace(req.DeviceID)
	return func(ctx context.Context, a *webAPI) error {
		return a.PlayContext(ctx, contextURI, offsetURI, deviceID, positionMS)
	}, nil
}

// action returns the Web API call for an action and its argument, refusing unknown actions and
// missing or out-of-range arguments.
func (req playerRequest) action(name string) (func(context.Context, *webAPI) error, error) {
	switch name {
	case "play":
		return req.play()
	case "pause":
		return func(ctx context.Context, a *webAPI) error { return a.Pause(ctx) }, nil
	case "next":
		return func(ctx context.Context, a *webAPI) error { return a.Next(ctx) }, nil
	case "previous":
		return func(ctx context.Context, a *webAPI) error { return a.Previous(ctx) }, nil
	case "seek":
		if req.PositionMS == nil || *req.PositionMS < 0 {
			return nil, errors.New("seek needs positionMs of 0 or more")
		}
		ms := *req.PositionMS
		return func(ctx context.Context, a *webAPI) error { return a.Seek(ctx, ms) }, nil
	case "volume":
		if req.Volume == nil || *req.Volume < 0 || *req.Volume > 100 {
			return nil, errors.New("volume needs volume from 0 to 100")
		}
		pct := *req.Volume
		return func(ctx context.Context, a *webAPI) error { return a.Volume(ctx, pct) }, nil
	case "shuffle":
		if req.Enabled == nil {
			return nil, errors.New("shuffle needs enabled")
		}
		on := *req.Enabled
		return func(ctx context.Context, a *webAPI) error { return a.Shuffle(ctx, on) }, nil
	case "repeat":
		switch req.Mode {
		case "off", "context", "track":
		default:
			return nil, errors.New("repeat needs mode off, context or track")
		}
		mode := req.Mode
		return func(ctx context.Context, a *webAPI) error { return a.Repeat(ctx, mode) }, nil
	}
	return nil, fmt.Errorf("unknown action %q", name)
}

func (s *Service) servePlayer(w http.ResponseWriter, r *http.Request) {
	var req playerRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	f, err := req.action(r.PathValue("action"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	// A play on a device waits for the playback to show there, as a transfer does. Only play
	// takes a deviceId; the other actions ignore it, so they set no target.
	target := ""
	if r.PathValue("action") == "play" {
		target = strings.TrimSpace(req.DeviceID)
	}
	s.runWebAPI(w, r, target, f)
}

// transferRequest is the body of POST /desktop/spotify/transfer.
type transferRequest struct {
	DeviceID string `json:"deviceId"`
	Play     bool   `json:"play"`
}

func (s *Service) serveTransfer(w http.ResponseWriter, r *http.Request) {
	var req transferRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	id := strings.TrimSpace(req.DeviceID)
	if id == "" {
		http.Error(w, "transfer needs deviceId", http.StatusBadRequest)
		return
	}
	s.runWebAPI(w, r, id, func(ctx context.Context, a *webAPI) error { return a.Transfer(ctx, id, req.Play) })
}

// runWebAPI sends a command to the Web API and answers 204, then has the poller fetch the
// playback it changed; target is the device a transfer moves it to, or "". Errors answer 409
// (no account, or the playback refused it), 403 (Premium or allowlisting needed), 429 with
// Retry-After, or 502. While Spotify asks to wait, it answers 429 without calling it.
func (s *Service) runWebAPI(
	w http.ResponseWriter,
	r *http.Request,
	target string,
	f func(context.Context, *webAPI) error,
) {
	if d := s.poll.heldFor(); d > 0 {
		tooMany(w, d)
		return
	}
	before := s.poll.current()
	api, _, err := s.webAPI()
	if err == nil {
		ctx, cancel := context.WithTimeout(r.Context(), commandTimeout)
		defer cancel()
		err = f(ctx, api)
	}
	if err != nil {
		s.webAPIError(w, r, err, "Spotify didn't take the command")
		return
	}
	s.poll.refresh(before, target)
	w.WriteHeader(http.StatusNoContent)
}

// queueView is GET /desktop/spotify/queue.
type queueView struct {
	Tracks []Track `json:"tracks"`
}

// serveQueue answers what is queued after the track playing on the account, fetched from the
// Web API on each request, with runWebAPI's errors.
func (s *Service) serveQueue(w http.ResponseWriter, r *http.Request) {
	if d := s.poll.heldFor(); d > 0 {
		tooMany(w, d)
		return
	}
	api, _, err := s.webAPI()
	var tracks []Track
	if err == nil {
		ctx, cancel := context.WithTimeout(r.Context(), commandTimeout)
		defer cancel()
		tracks, err = api.Queue(ctx)
	}
	if err != nil {
		s.webAPIError(w, r, err, "Spotify didn't send the queue")
		return
	}
	writeJSON(w, http.StatusOK, queueView{Tracks: tracks})
}
