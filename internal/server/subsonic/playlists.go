package subsonic

import (
	"strconv"

	"github.com/tallica/music-server/internal/library"
)

func (a *API) getPlaylists(c *call) (*response, error) {
	ps, err := a.Library.Playlists(c.ctx)
	if err != nil {
		return nil, err
	}
	out := &playlists{Playlists: make([]playlist, 0, len(ps))}
	for _, p := range ps {
		out.Playlists = append(out.Playlists, playlistOf(p, c.owner()))
	}
	r := ok()
	r.Playlists = out
	return r, nil
}

func (a *API) playlistResponse(c *call, p *library.Playlist) (*response, error) {
	entries, err := a.songs(c.ctx, p.Tracks)
	if err != nil {
		return nil, err
	}
	r := ok()
	r.Playlist = &playlistWithEntries{playlist: playlistOf(p.PlaylistSummary, c.owner()), Entries: entries}
	return r, nil
}

// playlistParam parses a playlist id parameter.
func playlistParam(c *call, name string) (int64, error) {
	s, err := c.required(name)
	if err != nil {
		return 0, err
	}
	id, valid := parseKind(s, prefixPlaylist)
	if !valid {
		return 0, errNotFound("playlist")
	}
	return id, nil
}

// trackParams parses repeated track id parameters.
func trackParams(c *call, name string) ([]int64, error) {
	var ids []int64
	for _, s := range c.strs(name) {
		id, valid := parseKind(s, prefixTrack)
		if !valid {
			return nil, errNotFound("song " + s)
		}
		ids = append(ids, id)
	}
	return ids, nil
}

func (a *API) getPlaylist(c *call) (*response, error) {
	id, err := playlistParam(c, "id")
	if err != nil {
		return nil, err
	}
	p, err := a.Library.Playlist(c.ctx, id)
	if err != nil {
		return nil, err
	}
	return a.playlistResponse(c, p)
}

// createPlaylist creates a playlist, or replaces the songs of the one named by playlistId.
func (a *API) createPlaylist(c *call) (*response, error) {
	tracks, err := trackParams(c, "songId")
	if err != nil {
		return nil, err
	}
	var p *library.Playlist
	if c.str("playlistId") != "" {
		id, err := playlistParam(c, "playlistId")
		if err != nil {
			return nil, err
		}
		if name := c.str("name"); name != "" {
			if _, err := a.Library.UpdatePlaylist(c.ctx, id, library.PlaylistPatch{Name: &name}); err != nil {
				return nil, err
			}
		}
		p, err = a.Library.SetPlaylistTracks(c.ctx, id, tracks)
		if err != nil {
			return nil, err
		}
	} else {
		name, err := c.required("name")
		if err != nil {
			return nil, err
		}
		p, err = a.Library.CreatePlaylist(c.ctx, name, "", tracks)
		if err != nil {
			return nil, err
		}
	}
	return a.playlistResponse(c, p)
}

func (a *API) updatePlaylist(c *call) (*response, error) {
	id, err := playlistParam(c, "playlistId")
	if err != nil {
		return nil, err
	}
	add, err := trackParams(c, "songIdToAdd")
	if err != nil {
		return nil, err
	}
	var remove []int
	for _, s := range c.strs("songIndexToRemove") {
		n, err := strconv.Atoi(s)
		if err != nil {
			return nil, &apiError{Code: codeGeneric, Message: "invalid songIndexToRemove: " + s}
		}
		remove = append(remove, n)
	}
	var patch library.PlaylistPatch
	if _, set := c.r.Form["name"]; set {
		name := c.str("name")
		patch.Name = &name
	}
	if _, set := c.r.Form["comment"]; set {
		comment := c.str("comment")
		patch.Comment = &comment
	}
	if patch.Name != nil || patch.Comment != nil {
		if _, err := a.Library.UpdatePlaylist(c.ctx, id, patch); err != nil {
			return nil, err
		}
	}
	if len(remove) > 0 {
		if _, err := a.Library.RemovePlaylistItems(c.ctx, id, remove); err != nil {
			return nil, err
		}
	}
	if len(add) > 0 {
		if _, err := a.Library.AddPlaylistTracks(c.ctx, id, add, -1); err != nil {
			return nil, err
		}
	}
	return ok(), nil
}

func (a *API) deletePlaylist(c *call) (*response, error) {
	id, err := playlistParam(c, "id")
	if err != nil {
		return nil, err
	}
	if err := a.Library.DeletePlaylist(c.ctx, id); err != nil {
		return nil, err
	}
	return ok(), nil
}
