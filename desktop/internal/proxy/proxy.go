// Package proxy serves the embedded web UI on loopback and forwards its API calls to musicd, so
// that the page, its REST calls and its events WebSocket share one origin.
package proxy

import (
	"bytes"
	"context"
	"errors"
	"html"
	"io/fs"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"

	"github.com/rs/zerolog/log"

	"github.com/tallica/music-server/internal/server/spa"
)

// MetaName is the name of the meta tag that tells the UI it runs in the desktop app; its content
// is the app's player id.
const MetaName = "musicd-desktop-player"

// upstreamPrefixes are the paths musicd serves to the UI. Everything else is the UI itself.
var upstreamPrefixes = []string{"/api/", "/art/", "/stream/"}

// New returns the handler for the proxy listening on loopback port port. It forwards the API to
// target and serves ui, with the desktop meta tag carrying playerID in index.html.
func New(target *url.URL, ui fs.FS, playerID string, port int) http.Handler {
	p := strconv.Itoa(port)
	hosts := map[string]bool{"localhost:" + p: true, "127.0.0.1:" + p: true}
	targetOrigin := target.Scheme + "://" + target.Host

	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.Host = target.Host
			// The Origin check in New let only the proxy's own origin through.
			if pr.In.Header.Get("Origin") != "" {
				pr.Out.Header.Set("Origin", targetOrigin)
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			rewriteCookies(resp.Header)
			rewriteLocation(resp.Header, target, "http://"+resp.Request.Context().Value(hostKey{}).(string))
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if !errors.Is(err, context.Canceled) {
				log.Warn().Err(err).Str("path", r.URL.Path).Msg("musicd unreachable")
			}
			http.Error(w, "musicd is unreachable", http.StatusBadGateway)
		},
	}
	files := spa.Handler(withMeta(ui, playerID))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Any page could otherwise reach the proxy by a DNS name that resolves to loopback.
		if !hosts[r.Host] {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		if o := r.Header.Get("Origin"); o != "" && o != "http://"+r.Host {
			http.Error(w, "cross-origin request refused", http.StatusForbidden)
			return
		}
		if upstream(r.URL.Path) {
			rp.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), hostKey{}, r.Host)))
			return
		}
		files.ServeHTTP(w, r)
	})
}

// hostKey carries the inbound Host into ModifyResponse, which sees only the outbound request.
type hostKey struct{}

func upstream(p string) bool {
	if p == "/healthz" {
		return true
	}
	for _, prefix := range upstreamPrefixes {
		if strings.HasPrefix(p, prefix) {
			return true
		}
	}
	return false
}

// rewriteCookies drops Secure and Domain from each Set-Cookie: the page is plain http on
// loopback, where the WebView would refuse a Secure cookie or one for musicd's domain.
func rewriteCookies(h http.Header) {
	lines := h.Values("Set-Cookie")
	if len(lines) == 0 {
		return
	}
	h.Del("Set-Cookie")
	for _, line := range lines {
		c, err := http.ParseSetCookie(line)
		if err != nil {
			h.Add("Set-Cookie", line)
			continue
		}
		c.Secure = false
		c.Domain = ""
		h.Add("Set-Cookie", c.String())
	}
}

// rewriteLocation points a redirect to musicd's own host back at the proxy.
func rewriteLocation(h http.Header, target *url.URL, origin string) {
	loc, err := url.Parse(h.Get("Location"))
	if err != nil || loc.Host == "" || !strings.EqualFold(loc.Host, target.Host) {
		return
	}
	h.Set("Location", origin+loc.RequestURI())
}

// withMeta returns ui with the desktop meta tag inserted into index.html. A nil ui stays nil, so
// that spa.Handler serves its placeholder page.
func withMeta(ui fs.FS, playerID string) fs.FS {
	if ui == nil {
		return nil
	}
	index, err := fs.ReadFile(ui, "index.html")
	if err != nil {
		return ui
	}
	meta := `<meta name="` + MetaName + `" content="` + html.EscapeString(playerID) + `">`
	i := bytes.Index(index, []byte("</head>"))
	if i < 0 {
		return ui
	}
	return metaFS{FS: ui, index: bytes.Join([][]byte{index[:i], []byte(meta), index[i:]}, nil)}
}

// metaFS serves index.html from memory. spa.Handler reads index.html only through fs.ReadFile.
type metaFS struct {
	fs.FS
	index []byte
}

func (m metaFS) ReadFile(name string) ([]byte, error) {
	if name == "index.html" {
		return bytes.Clone(m.index), nil
	}
	return fs.ReadFile(m.FS, name)
}
