package rest

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/tallica/music-server/internal/library"
)

func (a *API) registerPlaylists(h func(string, func(http.ResponseWriter, *http.Request) error)) {
	h("GET /playlists", a.listPlaylists)
	h("POST /playlists", a.createPlaylist)
	h("GET /playlists/{id}", a.getPlaylist)
	h("PATCH /playlists/{id}", a.patchPlaylist)
	h("DELETE /playlists/{id}", a.deletePlaylist)
	h("POST /playlists/{id}/items", a.addPlaylistItems)
	h("PATCH /playlists/{id}/items", a.patchPlaylistItems)
	h("GET /playlists/{id}/export.m3u8", a.exportPlaylist)
}

func (a *API) listPlaylists(w http.ResponseWriter, r *http.Request) error {
	ps, err := a.Library.Playlists(r.Context())
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"items": ps})
}

func (a *API) createPlaylist(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Name    string `json:"name"`
		Comment string `json:"comment"`
		trackSource
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	var ids []int64
	if !body.empty() {
		var err error
		if ids, err = a.resolveTracks(r, body.trackSource); err != nil {
			return err
		}
	}
	p, err := a.Library.CreatePlaylist(r.Context(), body.Name, body.Comment, ids)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, p)
	return nil
}

func (a *API) getPlaylist(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	p, err := a.Library.Playlist(r.Context(), id)
	if err != nil {
		return err
	}
	return ok(w, p)
}

func (a *API) patchPlaylist(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var body struct {
		Name    *string `json:"name"`
		Comment *string `json:"comment"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	p, err := a.Library.UpdatePlaylist(r.Context(), id, library.PlaylistPatch{Name: body.Name, Comment: body.Comment})
	if err != nil {
		return err
	}
	return ok(w, p)
}

func (a *API) deletePlaylist(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if err := a.Library.DeletePlaylist(r.Context(), id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) addPlaylistItems(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var body struct {
		trackSource
		Position *int `json:"position"` // absent: append
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	pos := -1
	if body.Position != nil {
		pos = *body.Position
	}
	ids, err := a.resolveTracks(r, body.trackSource)
	if err != nil {
		return err
	}
	p, err := a.Library.AddPlaylistTracks(r.Context(), id, ids, pos)
	if err != nil {
		return err
	}
	return ok(w, p)
}

func (a *API) patchPlaylistItems(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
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
	var p *library.Playlist
	switch {
	case body.Move != nil:
		p, err = a.Library.MovePlaylistItem(r.Context(), id, body.Move.From, body.Move.To)
	case len(body.Remove) > 0:
		p, err = a.Library.RemovePlaylistItems(r.Context(), id, body.Remove)
	default:
		return errBadRequest("move or remove is required")
	}
	if err != nil {
		return err
	}
	return ok(w, p)
}

func (a *API) exportPlaylist(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	name, body, err := a.Library.PlaylistM3U8(r.Context(), id)
	if err != nil {
		return err
	}
	file := strings.Map(func(c rune) rune {
		if strings.ContainsRune(`/\:*?"<>|`, c) || c < 32 {
			return '_'
		}
		return c
	}, name) + ".m3u8"
	w.Header().Set("Content-Type", "audio/x-mpegurl; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename*=UTF-8''%s`, url.PathEscape(file)))
	_, _ = w.Write(body)
	return nil
}
