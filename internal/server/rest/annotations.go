package rest

import (
	"net/http"

	"github.com/tallica/music-server/internal/events"
	"github.com/tallica/music-server/internal/library"
)

func (a *API) registerAnnotations(h func(string, func(http.ResponseWriter, *http.Request) error)) {
	for path, k := range map[string]library.Kind{
		"/tracks/{id}": library.KindTrack, "/albums/{id}": library.KindAlbum, "/artists/{id}": library.KindArtist,
	} {
		h("PUT "+path+"/star", a.star(k, true))
		h("DELETE "+path+"/star", a.star(k, false))
		h("PUT "+path+"/rating", a.rate(k))
	}
	h("GET /starred", a.starred)
	h("GET /most-played/albums", a.mostPlayedAlbums)
	h("GET /most-played/tracks", a.mostPlayedTracks)
	h("GET /history", a.history)
}

// annotated tells web clients that stars or ratings changed.
func (a *API) annotated(k library.Kind, id int64) {
	if a.Bus != nil {
		a.Bus.Publish(events.Event{Type: events.AnnotationsChanged, Data: map[string]any{"kind": k, "id": id}})
	}
}

func (a *API) star(k library.Kind, starred bool) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r)
		if err != nil {
			return err
		}
		if err := a.Library.SetStarred(r.Context(), k, []int64{id}, starred); err != nil {
			return err
		}
		a.annotated(k, id)
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
}

func (a *API) rate(k library.Kind) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r)
		if err != nil {
			return err
		}
		var body struct {
			Rating *int `json:"rating"`
		}
		if err := decode(r, &body); err != nil {
			return err
		}
		if body.Rating == nil {
			return errBadRequest("rating is required")
		}
		if err := a.Library.SetRating(r.Context(), k, id, *body.Rating); err != nil {
			return err
		}
		a.annotated(k, id)
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
}

func (a *API) starred(w http.ResponseWriter, r *http.Request) error {
	res, err := a.Library.Starred(r.Context())
	if err != nil {
		return err
	}
	return ok(w, res)
}

func (a *API) mostPlayedAlbums(w http.ResponseWriter, r *http.Request) error {
	limit, err := queryInt(r, "limit")
	if err != nil {
		return err
	}
	if limit <= 0 {
		limit = 20
	}
	items, err := a.Library.AlbumsByActivity(r.Context(), "frequent", limit, 0)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"items": items})
}

func (a *API) mostPlayedTracks(w http.ResponseWriter, r *http.Request) error {
	limit, err := queryInt(r, "limit")
	if err != nil {
		return err
	}
	items, err := a.Library.MostPlayedTracks(r.Context(), limit)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"items": items})
}

func (a *API) history(w http.ResponseWriter, r *http.Request) error {
	limit, err := queryInt(r, "limit")
	if err != nil {
		return err
	}
	cursor := r.URL.Query().Get("cursor")
	if _, err := library.DecodeCursor(cursor); err != nil {
		return errBadRequest(err.Error())
	}
	page, err := a.Library.History(r.Context(), limit, cursor)
	if err != nil {
		return err
	}
	return ok(w, page)
}
