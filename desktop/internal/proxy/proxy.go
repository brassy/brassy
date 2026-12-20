// Package proxy serves the embedded web UI on loopback and forwards its API calls to Brassy, so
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
	"sync/atomic"

	"github.com/rs/zerolog/log"

	"github.com/brassy/brassy/internal/server/spa"
)

// MetaName is the name of the meta tag that tells the UI it runs in the desktop app; its content
// is the app's player id.
const MetaName = "brassy-desktop-player"

// VersionMetaName is the name of the meta tag that carries the app's own version, which the UI
// shows in About beside the server's.
const VersionMetaName = "brassy-desktop-version"

// Meta is what the proxy tells the UI about the app, in meta tags of index.html.
type Meta struct {
	PlayerID string // the app's player id; always set
	Version  string // the app's version; no tag when empty
}

// upstreamPrefixes are the paths Brassy serves to the UI. Everything else is the UI itself.
var upstreamPrefixes = []string{"/api/", "/art/", "/stream/"}

// Proxy is the handler of the loopback server.
type Proxy struct {
	hosts   map[string]bool
	target  atomic.Pointer[url.URL]
	alone   atomic.Bool // the UI is served without a target
	setup   http.Handler
	files   http.Handler
	forward *httputil.ReverseProxy
}

// New returns the handler for the proxy listening on loopback port port. It serves ui, with the
// desktop meta tags from meta in index.html, after SetTarget or ServeUI, and forwards the API to
// the target. Until then, setup serves every path but the API. setup always serves /desktop/.
func New(ui fs.FS, meta Meta, port int, setup http.Handler) *Proxy {
	p := strconv.Itoa(port)
	px := &Proxy{
		hosts: map[string]bool{"localhost:" + p: true, "127.0.0.1:" + p: true},
		setup: setup,
		files: spa.Handler(withMeta(ui, meta)),
	}
	px.forward = &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			target := pr.In.Context().Value(reqKey{}).(reqInfo).target
			pr.SetURL(target)
			pr.Out.Host = target.Host
			// The Origin check in ServeHTTP let only the proxy's own origin through.
			if pr.In.Header.Get("Origin") != "" {
				pr.Out.Header.Set("Origin", target.Scheme+"://"+target.Host)
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			info := resp.Request.Context().Value(reqKey{}).(reqInfo)
			rewriteCookies(resp.Header)
			rewriteLocation(resp.Header, info.target, "http://"+info.host)
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if !errors.Is(err, context.Canceled) {
				log.Warn().Err(err).Str("path", r.URL.Path).Msg("server unreachable")
			}
			http.Error(w, "the Brassy server is unreachable", http.StatusBadGateway)
		},
	}
	return px
}

// SetTarget sets Brassy's base URL. The UI is served from then on.
func (px *Proxy) SetTarget(target *url.URL) {
	px.target.Store(target)
}

// ServeUI serves the UI before SetTarget, for Spotify; the API answers 503 until then.
func (px *Proxy) ServeUI() {
	px.alone.Store(true)
}

func (px *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Any page could otherwise reach the proxy by a DNS name that resolves to loopback.
	if !px.hosts[r.Host] {
		http.Error(w, "forbidden host", http.StatusForbidden)
		return
	}
	if o := r.Header.Get("Origin"); o != "" && o != "http://"+r.Host {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/desktop/") {
		px.setup.ServeHTTP(w, r)
		return
	}
	target := px.target.Load()
	switch {
	case upstream(r.URL.Path) && target == nil:
		http.Error(w, "not connected to a Brassy server", http.StatusServiceUnavailable)
	case upstream(r.URL.Path):
		info := reqInfo{host: r.Host, target: target}
		px.forward.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), reqKey{}, info)))
	case target == nil && !px.alone.Load():
		px.setup.ServeHTTP(w, r)
	default:
		px.files.ServeHTTP(w, r)
	}
}

// reqKey carries a reqInfo into the reverse proxy's hooks, which see only the outbound request.
type reqKey struct{}

// reqInfo is the inbound Host and the target that a forwarded request was sent to.
type reqInfo struct {
	host   string
	target *url.URL
}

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
// loopback, where the WebView would refuse a Secure cookie or one for Brassy's domain.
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

// rewriteLocation points a redirect to Brassy's own host back at the proxy.
func rewriteLocation(h http.Header, target *url.URL, origin string) {
	loc, err := url.Parse(h.Get("Location"))
	if err != nil || loc.Host == "" || !strings.EqualFold(loc.Host, target.Host) {
		return
	}
	h.Set("Location", origin+loc.RequestURI())
}

// withMeta returns ui with the desktop meta tags inserted into index.html. A nil ui stays nil, so
// that spa.Handler serves its placeholder page.
func withMeta(ui fs.FS, m Meta) fs.FS {
	if ui == nil {
		return nil
	}
	index, err := fs.ReadFile(ui, "index.html")
	if err != nil {
		return ui
	}
	var meta string
	if m.Version != "" {
		meta = metaTag(VersionMetaName, m.Version)
	}
	meta += metaTag(MetaName, m.PlayerID)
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

func metaTag(name, content string) string {
	return `<meta name="` + name + `" content="` + html.EscapeString(content) + `">`
}
