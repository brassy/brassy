package subsonic

import "net/http"

// trackFile resolves the id parameter to a track that exists.
func (a *API) trackFile(c *call) (int64, error) {
	s, err := c.required("id")
	if err != nil {
		return 0, err
	}
	id, valid := parseKind(s, prefixTrack)
	if !valid {
		return 0, errNotFound("song")
	}
	if _, err := a.Library.TrackFile(c.ctx, id); err != nil {
		return 0, err
	}
	return id, nil
}

// stream serves a song's original file. musicd does not transcode yet, so format
// and maxBitRate are ignored and apps get the original format, which they read from
// the response's Content-Type.
func (a *API) stream(w http.ResponseWriter, c *call) error {
	id, err := a.trackFile(c)
	if err != nil {
		return err
	}
	a.Streams.ServeTrack(w, c.r, id, "")
	return nil
}

// download serves a song's original file as an attachment.
func (a *API) download(w http.ResponseWriter, c *call) error {
	id, err := a.trackFile(c)
	if err != nil {
		return err
	}
	a.Streams.ServeTrack(w, c.r, id, "attachment")
	return nil
}

// getCoverArt serves artwork by its own id, or the artwork of a song, album, artist
// or playlist.
func (a *API) getCoverArt(w http.ResponseWriter, c *call) error {
	s, err := c.required("id")
	if err != nil {
		return err
	}
	size, err := c.int("size", 0)
	if err != nil {
		return err
	}
	prefix, id, valid := parseID(s)
	if !valid {
		return errNotFound("cover art")
	}
	art := id
	switch prefix {
	case prefixArtwork:
	case prefixPlaylist:
		p, err := a.Library.Playlists(c.ctx)
		if err != nil {
			return err
		}
		art = 0
		for _, pl := range p {
			if pl.ID == id && pl.Artwork != nil {
				art = pl.Artwork.ID
			}
		}
		if art == 0 {
			return errNotFound("cover art")
		}
	default:
		if art, err = a.Library.ArtworkFor(c.ctx, kindOf[prefix], id); err != nil {
			return err
		}
	}
	a.Artwork.Serve(w, c.r, art, max(size, 0))
	return nil
}
