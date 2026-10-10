package subsonic

import (
	"strconv"
	"time"

	"github.com/tallica/music-server/internal/events"
	"github.com/tallica/music-server/internal/library"
)

var kindOf = map[string]library.Kind{
	prefixTrack:  library.KindTrack,
	prefixAlbum:  library.KindAlbum,
	prefixArtist: library.KindArtist,
}

// starTargets groups the id, albumId and artistId parameters by kind. id may name
// songs, albums or artists, since the folder-based API shows albums and artists as
// directories.
func starTargets(c *call) (map[library.Kind][]int64, error) {
	out := map[library.Kind][]int64{}
	add := func(name, want string) error {
		for _, s := range c.strs(name) {
			prefix, id, valid := parseID(s)
			k, starrable := kindOf[prefix]
			if !valid || !starrable || (want != "" && prefix != want) {
				return errNotFound(s)
			}
			out[k] = append(out[k], id)
		}
		return nil
	}
	if err := add("id", ""); err != nil {
		return nil, err
	}
	if err := add("albumId", prefixAlbum); err != nil {
		return nil, err
	}
	if err := add("artistId", prefixArtist); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, errMissing("id, albumId or artistId")
	}
	return out, nil
}

func (a *API) setStarred(c *call, starred bool) (*response, error) {
	targets, err := starTargets(c)
	if err != nil {
		return nil, err
	}
	for k, ids := range targets {
		if err := a.Library.SetStarred(c.ctx, k, ids, starred); err != nil {
			return nil, err
		}
	}
	a.annotated()
	return ok(), nil
}

// annotated tells web clients that stars or ratings changed.
func (a *API) annotated() {
	if a.Bus != nil {
		a.Bus.Publish(events.Event{Type: events.AnnotationsChanged, Data: map[string]any{}})
	}
}

func (a *API) star(c *call) (*response, error) { return a.setStarred(c, true) }

func (a *API) unstar(c *call) (*response, error) { return a.setStarred(c, false) }

func (a *API) setRating(c *call) (*response, error) {
	s, err := c.required("id")
	if err != nil {
		return nil, err
	}
	if _, err := c.required("rating"); err != nil {
		return nil, err
	}
	rating, err := c.int("rating", 0)
	if err != nil {
		return nil, err
	}
	prefix, id, valid := parseID(s)
	k, ratable := kindOf[prefix]
	if !valid || !ratable {
		return nil, errNotFound(s)
	}
	if err := a.Library.SetRating(c.ctx, k, id, rating); err != nil {
		return nil, err
	}
	a.annotated()
	return ok(), nil
}

// scrobble records plays. Now-playing notifications (submission=false) are accepted
// and ignored.
func (a *API) scrobble(c *call) (*response, error) {
	ids := c.strs("id")
	if len(ids) == 0 {
		return nil, errMissing("id")
	}
	if s := c.str("submission"); s != "" {
		if submit, err := strconv.ParseBool(s); err == nil && !submit {
			return ok(), nil
		}
	}
	times := c.strs("time")
	device := "subsonic"
	if client := c.str("c"); client != "" {
		device += ":" + client
	}
	for i, s := range ids {
		id, valid := parseKind(s, prefixTrack)
		if !valid {
			return nil, errNotFound("song " + s)
		}
		at := time.Now()
		if i < len(times) {
			if ms, err := strconv.ParseInt(times[i], 10, 64); err == nil && ms > 0 {
				at = time.UnixMilli(ms)
			}
		}
		if err := a.Library.RecordPlay(c.ctx, id, device, at); err != nil {
			return nil, err
		}
	}
	return ok(), nil
}
