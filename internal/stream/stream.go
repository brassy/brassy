// Package stream serves track bytes to players over HTTP.
package stream

import (
	"context"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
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
	// OnDone, if set, is told how far each GET stream got when it ends, finished or
	// cut off (by the player, or by musicd shutting down).
	OnDone func(Delivery)
}

// Delivery is how far into a track's file one stream request got, as file offsets.
// A spliced stream's prefix counts as the file's first bytes when it is them (Ogg
// header pages), and as none of them when it was built for the stream (an M4A
// head). The bytes a splice skips count as reached, so From and Sent are not the
// body's offset and length, and Sent is not a count of bytes written.
type Delivery struct {
	TrackID int64
	Addr    string // the player's IP address
	From    int64  // the file offset the stream starts at
	Sent    int64  // the span from From to End, skipped bytes included
	Size    int64  // the file's size
}

// End is the file offset after the last byte sent.
func (d Delivery) End() int64 { return d.From + d.Sent }

// Complete reports whether the stream reached the end of the file.
func (d Delivery) Complete() bool { return d.End() >= d.Size }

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
	sq, err := parseSplice(r.URL.Query())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	h.serve(w, r, id, "", sq)
}

// ServeTrack serves a track's original bytes. A non-empty disposition ("attachment")
// is sent as Content-Disposition with the file's name.
func (h *Handler) ServeTrack(w http.ResponseWriter, r *http.Request, id int64, disposition string) {
	h.serve(w, r, id, disposition, nil)
}

// serve serves a track's bytes, or the spliced stream sq asks for.
func (h *Handler) serve(w http.ResponseWriter, r *http.Request, id int64, disposition string, sq *spliceRequest) {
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
	var body io.ReadSeeker = f
	var sp *splice
	if sq != nil {
		if sp, err = sq.open(f, f.Size()); err != nil {
			h.Log.Debug().Err(err).Int64("track", id).Msg("splice")
			code := http.StatusInternalServerError
			if errors.Is(err, errRange) {
				code = http.StatusRequestedRangeNotSatisfiable
			}
			http.Error(w, err.Error(), code)
			return
		}
		body = sp
	}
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
	ev := h.Log.Debug().Int64("track", id).Str("remote", r.RemoteAddr).Str("range", r.Header.Get("Range")).
		Str("method", r.Method)
	if sp != nil {
		ev = ev.Int("head", len(sp.prefix)).Int64("from", sp.from).Int64("end", sp.end)
	}
	ev.Msg("stream")
	// A player can take minutes to fetch a track, and shutdown must not wait for it.
	// When the request's context ends (which includes the server shutting down), a
	// write blocked on a player that has stopped reading (its buffer is full) is cut
	// off, and the reader stops.
	rc := http.NewResponseController(w)
	stop := context.AfterFunc(r.Context(), func() { _ = rc.SetWriteDeadline(time.Now()) })
	defer stop()
	cw := &countingWriter{ResponseWriter: w}
	// ServeContent handles Range, If-Range, HEAD and Content-Length.
	http.ServeContent(cw, r, "", f.ModTime().Truncate(time.Second), &ctxReader{ReadSeeker: body, ctx: r.Context()})
	if h.OnDone != nil && r.Method == http.MethodGet && (cw.status == 0 || cw.status/100 == 2) {
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		start := rangeStart(r.Header.Get("Range"))
		from, end := start, start+cw.n
		if sp != nil {
			from, end = sp.fileOffset(start), sp.fileOffset(end)
		}
		h.OnDone(Delivery{TrackID: id, Addr: host, From: from, Sent: end - from, Size: f.Size()})
	}
}

// rangeStart is the first byte a "bytes=N-" or "bytes=N-M" Range asks for, or 0.
func rangeStart(h string) int64 {
	spec, ok := strings.CutPrefix(h, "bytes=")
	if !ok || strings.Contains(spec, ",") {
		return 0
	}
	first, _, _ := strings.Cut(spec, "-")
	n, err := strconv.ParseInt(strings.TrimSpace(first), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// countingWriter counts the body bytes written.
type countingWriter struct {
	http.ResponseWriter
	n      int64
	status int
}

func (c *countingWriter) WriteHeader(code int) {
	c.status = code
	c.ResponseWriter.WriteHeader(code)
}

func (c *countingWriter) Write(b []byte) (int, error) {
	n, err := c.ResponseWriter.Write(b)
	c.n += int64(n)
	return n, err
}

// Unwrap lets http.ResponseController reach the connection.
func (c *countingWriter) Unwrap() http.ResponseWriter { return c.ResponseWriter }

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
