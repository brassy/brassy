// Package spa serves the embedded web UI with a fallback to index.html for
// client-side routes.
package spa

import (
	"bytes"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

const placeholder = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>Brassy</title>
<meta name="viewport" content="width=device-width,initial-scale=1"></head>
<body style="font-family:system-ui;background:#0b0b0f;color:#e5e5e5;padding:2rem">
<h1>Brassy</h1><p>The web UI was not built into this binary. Run <code>make build</code>.</p>
</body></html>`

// Handler serves files from assets. Unknown paths get index.html so that
// client-side routes work on reload, except for missing asset files. A nil assets FS serves
// a placeholder page.
func Handler(assets fs.FS) http.Handler {
	if assets == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(placeholder))
		})
	}
	index, _ := fs.ReadFile(assets, "index.html")
	files := http.FileServerFS(assets)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		p := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if p != "" && p != "index.html" {
			if st, err := fs.Stat(assets, p); err == nil && !st.IsDir() {
				if strings.HasPrefix(p, "assets/") {
					// Vite emits content-hashed file names under assets/.
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				files.ServeHTTP(w, r)
				return
			}
			// A missing file is one under assets/ or at the top level, like favicon.svg.
			// Deeper paths are client-side routes, whose folder names may have dots
			// ("/folders/1/Mr. Bungle", "/folders/1/Album.zip").
			if path.Ext(p) != "" && (strings.HasPrefix(p, "assets/") || !strings.Contains(p, "/")) {
				http.NotFound(w, r)
				return
			}
		}
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(index))
	})
}
