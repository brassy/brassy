package artwork

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"
)

// Path is the URL path of artwork id at size. version, from the library's
// Artwork.Version, keys the cache to the image bytes: ids can be reused.
func Path(id int64, version string, size int) string {
	p := fmt.Sprintf("/art/%d?size=%d", id, size)
	if version != "" {
		p += "&v=" + version
	}
	return p
}

// ServeHTTP serves GET /art/{id}?size=N&v=V. The response is immutable for a
// given id, size and v, so it carries an ETag and a one-year Cache-Control.
func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "bad artwork id", http.StatusBadRequest)
		return
	}
	size := 0
	if v := r.URL.Query().Get("size"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			http.Error(w, "bad size", http.StatusBadRequest)
			return
		}
		size = n
	}
	s.Serve(w, r, id, size)
}

// Serve serves artwork id, resized to fit size pixels (0 for the original).
func (s *Service) Serve(w http.ResponseWriter, r *http.Request, id int64, size int) {
	size = SnapSize(size)
	rec, err := s.lookup(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	etag := fmt.Sprintf(`"%s-%d"`, rec.hash[:16], size)
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	var data []byte
	mime := rec.mime
	if size == 0 {
		data, err = s.original(rec)
	} else {
		data, err = s.resized(rec, size)
		mime = "image/jpeg"
	}
	if err != nil {
		s.log.Warn().Err(err).Int64("artwork", id).Msg("artwork unavailable")
		// The source may come back, so the failure must not be cached like the image.
		w.Header().Del("ETag")
		w.Header().Del("Cache-Control")
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", mime)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
}
