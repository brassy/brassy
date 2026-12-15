package rest

import (
	"errors"
	"net/http"
	"time"

	"github.com/brassy/brassy/internal/library"
	"github.com/brassy/brassy/internal/playback"
)

type handlerFn = func(pattern string, fn func(w http.ResponseWriter, r *http.Request) error)

func (a *API) registerPlayback(h handlerFn) {
	h("GET /devices", a.listDevices)
	h("GET /devices/{device}", a.getDevice)
	h("PATCH /devices/{device}", a.patchDevice)
	h("POST /devices/discover", a.discover)

	h("GET /sessions", a.listSessions)
	h("GET /sessions/{device}", a.getSession)
	h("GET /sessions/{device}/queue", a.getQueue)
	h("POST /sessions/{device}/queue", a.addToQueue)
	h("PATCH /sessions/{device}/queue", a.patchQueue)
	h("DELETE /sessions/{device}/queue", a.clearQueue)
	h("POST /sessions/{device}/play", a.play)
	h(
		"POST /sessions/{device}/pause",
		a.simple(func(s *playback.Session, r *http.Request) error { return s.Pause(r.Context()) }),
	)
	h(
		"POST /sessions/{device}/stop",
		a.simple(func(s *playback.Session, r *http.Request) error { return s.Stop(r.Context()) }),
	)
	h(
		"POST /sessions/{device}/next",
		a.simple(func(s *playback.Session, r *http.Request) error { return s.Next(r.Context()) }),
	)
	h(
		"POST /sessions/{device}/previous",
		a.simple(func(s *playback.Session, r *http.Request) error { return s.Previous(r.Context()) }),
	)
	h("POST /sessions/{device}/seek", a.seek)
	h("PUT /sessions/{device}/volume", a.volume)
	h("PUT /sessions/{device}/mode", a.mode)
	h("POST /sessions/{device}/transfer", a.transfer)
}

func mapPlaybackError(err error) *apiError {
	var pe *playback.PlayerError
	switch {
	case errors.Is(err, playback.ErrNoDevice):
		return &apiError{http.StatusNotFound, "not_found", err.Error()}
	case errors.Is(err, playback.ErrOffline):
		return &apiError{http.StatusConflict, "offline", err.Error()}
	case errors.Is(err, playback.ErrEmptyQueue):
		return &apiError{http.StatusConflict, "empty_queue", err.Error()}
	case errors.Is(err, playback.ErrBadIndex), errors.Is(err, playback.ErrUnsupported):
		return &apiError{http.StatusBadRequest, "bad_request", err.Error()}
	case errors.As(err, &pe):
		return &apiError{http.StatusBadGateway, "player_error", err.Error()}
	}
	return nil
}

func (a *API) listDevices(w http.ResponseWriter, r *http.Request) error {
	return ok(w, map[string]any{"items": a.Playback.Registry().List()})
}

func (a *API) getDevice(w http.ResponseWriter, r *http.Request) error {
	d, found := a.Playback.Registry().Get(r.PathValue("device"))
	if !found {
		return errNotFound("unknown device " + r.PathValue("device"))
	}
	return ok(w, d)
}

func (a *API) patchDevice(w http.ResponseWriter, r *http.Request) error {
	var p playback.DevicePatch
	if err := decode(r, &p); err != nil {
		return err
	}
	d, err := a.Playback.Registry().Update(r.Context(), r.PathValue("device"), p)
	if err != nil {
		return err
	}
	return ok(w, d)
}

func (a *API) discover(w http.ResponseWriter, r *http.Request) error {
	a.Playback.Registry().Discover(a.background())
	w.WriteHeader(http.StatusAccepted)
	return nil
}

func (a *API) listSessions(w http.ResponseWriter, r *http.Request) error {
	return ok(w, map[string]any{"items": a.Playback.Snapshots()})
}

func (a *API) session(r *http.Request) (*playback.Session, error) {
	return a.Playback.Session(r.PathValue("device"))
}

func (a *API) getSession(w http.ResponseWriter, r *http.Request) error {
	s, err := a.session(r)
	if err != nil {
		return err
	}
	return ok(w, s.Snapshot())
}

func (a *API) simple(
	fn func(s *playback.Session, r *http.Request) error,
) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		s, err := a.session(r)
		if err != nil {
			return err
		}
		if err := fn(s, r); err != nil {
			return err
		}
		return ok(w, s.Snapshot())
	}
}

func (a *API) getQueue(w http.ResponseWriter, r *http.Request) error {
	s, err := a.session(r)
	if err != nil {
		return err
	}
	offset, err := library.DecodeCursor(r.URL.Query().Get("cursor"))
	if err != nil {
		return errBadRequest(err.Error())
	}
	limit, err := queryInt(r, "limit")
	if err != nil {
		return err
	}
	if limit <= 0 {
		limit = 200
	}
	limit = min(limit, 1000)
	page, err := s.Queue(r.Context(), offset, limit)
	if err != nil {
		return err
	}
	return ok(w, page)
}

// trackSource names a set of tracks: exactly one field is set.
type trackSource struct {
	TrackIDs   []int64 `json:"trackIds"`
	AlbumID    int64   `json:"albumId"`
	ArtistID   int64   `json:"artistId"`
	PlaylistID int64   `json:"playlistId"`
	Folder     *string `json:"folder"`
}

func (q trackSource) empty() bool {
	return len(q.TrackIDs) == 0 && q.AlbumID == 0 && q.ArtistID == 0 && q.PlaylistID == 0 && q.Folder == nil
}

type queueRequest struct {
	trackSource
	Mode       string `json:"mode"`
	Play       bool   `json:"play"`
	StartIndex int    `json:"startIndex"`
}

func (a *API) resolveTracks(r *http.Request, q trackSource) ([]int64, error) {
	ctx := r.Context()
	var tracks []library.Track
	var err error
	switch {
	case len(q.TrackIDs) > 0:
		tracks, err = a.Library.Tracks(ctx, q.TrackIDs)
	case q.AlbumID > 0:
		tracks, err = a.Library.AlbumTracks(ctx, q.AlbumID)
	case q.ArtistID > 0:
		tracks, err = a.Library.ArtistTracks(ctx, q.ArtistID)
	case q.Folder != nil:
		tracks, err = a.Library.FolderTracks(ctx, *q.Folder)
	case q.PlaylistID > 0:
		if _, err := a.Library.Playlist(ctx, q.PlaylistID); err != nil {
			return nil, err
		}
		tracks, err = a.Library.PlaylistTracks(ctx, q.PlaylistID)
	default:
		return nil, errBadRequest("one of trackIds, albumId, artistId, playlistId or folder is required")
	}
	if err != nil {
		return nil, err
	}
	if len(tracks) == 0 {
		return nil, errNotFound("no tracks found")
	}
	ids := make([]int64, len(tracks))
	for i, t := range tracks {
		ids[i] = t.ID
	}
	return ids, nil
}

func (a *API) addToQueue(w http.ResponseWriter, r *http.Request) error {
	s, err := a.session(r)
	if err != nil {
		return err
	}
	var q queueRequest
	if err := decode(r, &q); err != nil {
		return err
	}
	switch q.Mode {
	case "", playback.ModeReplace, playback.ModeAppend, playback.ModeNext:
	default:
		return errBadRequest("mode must be replace, append or next")
	}
	ids, err := a.resolveTracks(r, q.trackSource)
	if err != nil {
		return err
	}
	if err := s.Enqueue(r.Context(), ids, q.Mode, q.Play, q.StartIndex); err != nil {
		return err
	}
	return ok(w, s.Snapshot())
}

func (a *API) patchQueue(w http.ResponseWriter, r *http.Request) error {
	s, err := a.session(r)
	if err != nil {
		return err
	}
	var body struct {
		Move *struct {
			From int `json:"from"`
			To   int `json:"to"`
		} `json:"move"`
		Remove []int `json:"remove"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	switch {
	case body.Move != nil:
		err = s.Move(r.Context(), body.Move.From, body.Move.To)
	case len(body.Remove) > 0:
		err = s.Remove(r.Context(), body.Remove)
	default:
		return errBadRequest("move or remove is required")
	}
	if err != nil {
		return err
	}
	return ok(w, s.Snapshot())
}

func (a *API) clearQueue(w http.ResponseWriter, r *http.Request) error {
	s, err := a.session(r)
	if err != nil {
		return err
	}
	if err := s.Clear(r.Context()); err != nil {
		return err
	}
	return ok(w, s.Snapshot())
}

func (a *API) play(w http.ResponseWriter, r *http.Request) error {
	s, err := a.session(r)
	if err != nil {
		return err
	}
	var body struct {
		Index *int `json:"index"`
	}
	if r.ContentLength != 0 {
		if err := decode(r, &body); err != nil {
			return err
		}
	}
	if err := s.Play(r.Context(), body.Index); err != nil {
		return err
	}
	return ok(w, s.Snapshot())
}

func (a *API) seek(w http.ResponseWriter, r *http.Request) error {
	s, err := a.session(r)
	if err != nil {
		return err
	}
	var body struct {
		PositionMS *int64 `json:"positionMs"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if body.PositionMS == nil || *body.PositionMS < 0 {
		return errBadRequest("positionMs is required")
	}
	if err := s.Seek(r.Context(), time.Duration(*body.PositionMS)*time.Millisecond); err != nil {
		return err
	}
	return ok(w, s.Snapshot())
}

func (a *API) volume(w http.ResponseWriter, r *http.Request) error {
	s, err := a.session(r)
	if err != nil {
		return err
	}
	var body struct {
		Volume *int  `json:"volume"`
		Muted  *bool `json:"muted"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if body.Volume == nil && body.Muted == nil {
		return errBadRequest("volume or muted is required")
	}
	if body.Volume != nil {
		if *body.Volume < 0 || *body.Volume > 100 {
			return errBadRequest("volume must be between 0 and 100")
		}
		if err := s.SetVolume(r.Context(), *body.Volume); err != nil {
			return err
		}
	}
	if body.Muted != nil {
		if err := s.SetMute(r.Context(), *body.Muted); err != nil {
			return err
		}
	}
	return ok(w, s.Snapshot())
}

func (a *API) mode(w http.ResponseWriter, r *http.Request) error {
	s, err := a.session(r)
	if err != nil {
		return err
	}
	var body struct {
		Shuffle *bool   `json:"shuffle"`
		Repeat  *string `json:"repeat"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if err := s.SetMode(r.Context(), body.Shuffle, body.Repeat); err != nil {
		return err
	}
	return ok(w, s.Snapshot())
}

func (a *API) transfer(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		ToDeviceID string `json:"toDeviceId"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if body.ToDeviceID == "" {
		return errBadRequest("toDeviceId is required")
	}
	if err := a.Playback.Transfer(r.Context(), r.PathValue("device"), body.ToDeviceID); err != nil {
		return err
	}
	s, err := a.Playback.Session(body.ToDeviceID)
	if err != nil {
		return err
	}
	return ok(w, s.Snapshot())
}
