// Package links opens the UI's external links in the user's browser. The app's window drops a click
// on a link that asks for a new window.
package links

import (
	"encoding/json"
	"mime"
	"net/http"
	"net/url"

	"github.com/rs/zerolog/log"
)

// maxBody caps the request, which holds one URL.
const maxBody = 8 << 10

// Handler serves POST /desktop/open, whose {"url"} it passes to open. It takes https URLs only, so
// that a page can't start a file or another app.
func Handler(open func(url string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// A plain form on another site can't send JSON.
		if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/json" {
			http.Error(w, "want application/json", http.StatusUnsupportedMediaType)
			return
		}
		var req struct {
			URL string `json:"url"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(&req); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		u, err := url.Parse(req.URL)
		if err != nil || u.Scheme != "https" || u.Host == "" {
			http.Error(w, "url must be an https URL", http.StatusBadRequest)
			return
		}
		if err := open(u.String()); err != nil {
			log.Warn().Err(err).Msg("open a link in the browser")
			http.Error(w, "The link didn't open in the browser", http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
