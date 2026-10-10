// Package stream serves track bytes to players over HTTP.
package stream

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"strconv"
	"time"

	"github.com/rs/zerolog"

	"github.com/tallica/music-server/internal/library"
	"github.com/tallica/music-server/internal/zipfs"
)

// DLNA flags for a seekable, original-bytes stream: streaming transfer mode,
// background transfer mode, connection stalling and DLNA v1.5.
const dlnaFlags = "01700000000000000000000000000000"

// ContentFeatures returns the contentFeatures.dlna.org value for a stream.
// Byte-range seeking (OP=01) is supported for original files; transcoded
// streams use OP=00 and CI=1.
func ContentFeatures(transcoded bool) string {
	if transcoded {
		return "DLNA.ORG_OP=00;DLNA.ORG_CI=1;DLNA.ORG_FLAGS=" + dlnaFlags
	}
	return "DLNA.ORG_OP=01;DLNA.ORG_CI=0;DLNA.ORG_FLAGS=" + dlnaFlags
}

// ProtocolInfo returns a UPnP res@protocolInfo value for a MIME type.
func ProtocolInfo(mime string, transcoded bool) string {
	return "http-get:*:" + mime + ":" + ContentFeatures(transcoded)
}

// Handler serves GET and HEAD /stream/{id}.
type Handler struct {
	Library *library.Service
	Log     zerolog.Logger
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "bad track id", http.StatusBadRequest)
		return
	}
	switch r.URL.Query().Get("fmt") {
	case "", "raw":
	default:
		http.Error(w, "transcoding is not available yet", http.StatusNotImplemented)
		return
	}
	h.ServeTrack(w, r, id, "")
}

// ServeTrack serves a track's original bytes. A non-empty disposition ("attachment")
// is sent as Content-Disposition with the file's name.
func (h *Handler) ServeTrack(w http.ResponseWriter, r *http.Request, id int64, disposition string) {
	tf, err := h.Library.TrackFile(r.Context(), id)
	if errors.Is(err, library.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	f, err := zipfs.Open(tf.Path) // a file on disk, or one stored in a zip archive
	if err != nil {
		h.Log.Warn().Err(err).Int64("track", id).Msg("open track")
		http.Error(w, "track file unavailable", http.StatusNotFound)
		return
	}
	defer f.Close()
	hdr := w.Header()
	hdr.Set("Content-Type", tf.MIME)
	hdr.Set("Accept-Ranges", "bytes")
	hdr.Set("Cache-Control", "no-cache")
	if disposition != "" {
		hdr.Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": filepath.Base(tf.Path)}))
	}
	if r.Header.Get("getcontentFeatures.dlna.org") == "1" {
		hdr.Set("contentFeatures.dlna.org", ContentFeatures(false))
	}
	if r.Header.Get("transferMode.dlna.org") != "" || r.Header.Get("getcontentFeatures.dlna.org") == "1" {
		hdr.Set("transferMode.dlna.org", "Streaming")
	}
	h.Log.Debug().Int64("track", id).Str("remote", r.RemoteAddr).Str("range", r.Header.Get("Range")).
		Str("method", r.Method).Msg("stream")
	// A player can take minutes to fetch a track, and shutdown must not wait for it.
	// When the request's context ends (which includes the server shutting down), a
	// write blocked on a player that has stopped reading (its buffer is full) is cut
	// off, and the reader stops.
	rc := http.NewResponseController(w)
	stop := context.AfterFunc(r.Context(), func() { _ = rc.SetWriteDeadline(time.Now()) })
	defer stop()
	// ServeContent handles Range, If-Range, HEAD and Content-Length.
	http.ServeContent(w, r, "", f.ModTime().Truncate(time.Second), &ctxReader{ReadSeeker: f, ctx: r.Context()})
}

// ctxReader fails reads once ctx is done.
type ctxReader struct {
	io.ReadSeeker
	ctx context.Context
}

func (r *ctxReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.ReadSeeker.Read(p)
}
