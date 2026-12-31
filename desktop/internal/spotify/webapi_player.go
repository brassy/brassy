package spotify

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/rs/zerolog/log"
)

// Play resumes the playback.
func (a *webAPI) Play(ctx context.Context) error { return a.setting(ctx, "play", nil) }

// PlayContext starts contextURI (an album, a playlist, an artist or Liked Songs, the last to
// verify against the real service): the track or episode offsetURI inside it, or, when offsetURI
// is "", the context from its start. A deviceID makes it start on that device, which works with
// no playback session; "" plays on the active device. A positionMS of 0 is left out of the body.
func (a *webAPI) PlayContext(
	ctx context.Context,
	contextURI, offsetURI, deviceID string,
	positionMS int64,
) error {
	type offset struct {
		URI string `json:"uri"`
	}
	body := struct {
		ContextURI string  `json:"context_uri"`
		Offset     *offset `json:"offset,omitempty"`
		PositionMS int64   `json:"position_ms,omitempty"`
	}{ContextURI: contextURI, PositionMS: positionMS}
	if offsetURI != "" {
		body.Offset = &offset{URI: offsetURI}
	}
	return a.play(ctx, body, deviceID)
}

// PlayTracks plays the tracks uris in order, with no context, on deviceID or, when it is "", on the
// active device.
func (a *webAPI) PlayTracks(ctx context.Context, uris []string, deviceID string, positionMS int64) error {
	body := struct {
		URIs       []string `json:"uris"`
		PositionMS int64    `json:"position_ms,omitempty"`
	}{URIs: uris, PositionMS: positionMS}
	return a.play(ctx, body, deviceID)
}

func (a *webAPI) play(ctx context.Context, body any, deviceID string) error {
	var q url.Values
	if deviceID != "" {
		q = url.Values{"device_id": {deviceID}}
	}
	_, err := a.do(ctx, http.MethodPut, "/me/player/play", q, body, nil)
	return err
}

// Pause pauses the playback.
func (a *webAPI) Pause(ctx context.Context) error {
	return a.setting(ctx, "pause", nil)
}

// Next skips to the next track.
func (a *webAPI) Next(ctx context.Context) error { return a.command(ctx, http.MethodPost, "next", nil) }

// Previous skips to the previous track.
func (a *webAPI) Previous(ctx context.Context) error {
	return a.command(ctx, http.MethodPost, "previous", nil)
}

// Seek moves to ms into the track.
func (a *webAPI) Seek(ctx context.Context, ms int64) error {
	return a.setting(ctx, "seek", url.Values{"position_ms": {strconv.FormatInt(ms, 10)}})
}

// Volume sets the active device's volume, 0 to 100.
func (a *webAPI) Volume(ctx context.Context, pct int) error {
	return a.setting(ctx, "volume", url.Values{"volume_percent": {strconv.Itoa(pct)}})
}

// Shuffle turns shuffle on or off.
func (a *webAPI) Shuffle(ctx context.Context, on bool) error {
	return a.setting(ctx, "shuffle", url.Values{"state": {strconv.FormatBool(on)}})
}

// Repeat sets the repeat mode: off, context or track.
func (a *webAPI) Repeat(ctx context.Context, mode string) error {
	return a.setting(ctx, "repeat", url.Values{"state": {mode}})
}

func (a *webAPI) command(ctx context.Context, method, action string, q url.Values) error {
	_, err := a.do(ctx, method, "/me/player/"+action, q, nil, nil)
	return err
}

// setting is command, with PUT, for an action that sets the playback to a state, so sending it twice does no
// harm: after a server error, or a request that didn't get through, it is sent once more. A skip
// is never sent again, since the first may have been taken.
func (a *webAPI) setting(ctx context.Context, action string, q url.Values) error {
	err := a.command(ctx, http.MethodPut, action, q)
	if !passing(ctx, err) {
		return err
	}
	log.Debug().Err(err).Str("action", action).Msg("spotify: sending the command again")
	t := time.NewTimer(settingRetry)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return err
	case <-t.C:
	}
	return a.command(ctx, http.MethodPut, action, q)
}

// passing says whether err may pass on a second try: a 5xx answer, or a request that didn't get
// through. Refusals, a 429 and a lost sign-in won't.
func passing(ctx context.Context, err error) bool {
	if err == nil || ctx.Err() != nil {
		return false
	}
	if se, ok := errors.AsType[*statusError](err); ok {
		return se.status >= http.StatusInternalServerError
	}
	var rl *RateLimitError
	var pe *PlayerError
	return !errors.Is(err, ErrDisconnected) && !errors.Is(err, ErrForbidden) &&
		!errors.As(err, &rl) && !errors.As(err, &pe)
}
