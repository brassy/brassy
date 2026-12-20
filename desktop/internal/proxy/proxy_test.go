package proxy

import (
	"context"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/coder/websocket"

	"github.com/brassy/brassy/web"
)

const (
	testPort   = 47800
	testPlayer = "slimproto:02:00:00:00:00:01"
	ownOrigin  = "http://localhost:47800"
	indexHTML  = "<!doctype html><html><head><title>Brassy</title></head><body></body></html>"
	assetJS    = "console.log('</head>')"
)

var testUI = fstest.MapFS{
	"index.html":     {Data: []byte(indexHTML)},
	"assets/app.js":  {Data: []byte(assetJS)},
	"favicon.svg":    {Data: []byte("<svg/>")},
	"assets/app.css": {Data: []byte("body{}")},
}

// newProxy returns the proxy in front of upstream, served by a test server, and the URL it is
// reached at.
func newProxy(t *testing.T, upstream http.Handler, ui fstest.MapFS) *url.URL {
	t.Helper()
	up := httptest.NewServer(upstream)
	t.Cleanup(up.Close)
	return newProxyTo(t, up.URL, ui)
}

func newProxyTo(t *testing.T, target string, ui fstest.MapFS) *url.URL {
	t.Helper()
	u, err := url.Parse(target)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(connected(u, ui, testPlayer))
	t.Cleanup(srv.Close)
	pu, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return pu
}

// reply is a response from the proxy, with its body read.
type reply struct {
	status int
	header http.Header
	body   string
}

// do sends a request to the proxy at pu with the Host header of the proxy's own origin, as the
// WebView does, and the given extra headers. Redirects are not followed.
func do(t *testing.T, pu *url.URL, method, path string, hdr map[string]string) reply {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, pu.String()+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "localhost:" + strconv.Itoa(testPort)
	for k, v := range hdr {
		if k == "Host" {
			req.Host = v
			continue
		}
		req.Header.Set(k, v)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return reply{resp.StatusCode, resp.Header, string(b)}
}

// setupPage stands in for the connect page.
var setupPage = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	_, _ = io.WriteString(w, "setup "+r.URL.Path)
})

// connected returns a proxy that forwards to u.
func connected(u *url.URL, ui fs.FS, player string) *Proxy {
	px := New(ui, Meta{PlayerID: player}, testPort, setupPage)
	px.SetTarget(u)
	return px
}

func okUpstream() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "upstream "+r.URL.Path)
	})
}

func TestHostIsChecked(t *testing.T) {
	pu := newProxy(t, okUpstream(), testUI)
	for _, host := range []string{"evil.example:47800", "localhost:8080", "localhost", "[::1]:47800"} {
		for _, path := range []string{"/", "/api/v1/ping"} {
			if resp := do(
				t,
				pu,
				http.MethodGet,
				path,
				map[string]string{"Host": host},
			); resp.status != http.StatusForbidden {
				t.Errorf("Host %s, %s: status %d, want 403", host, path, resp.status)
			}
		}
	}
	for _, host := range []string{"localhost:47800", "127.0.0.1:47800"} {
		if resp := do(
			t,
			pu,
			http.MethodGet,
			"/api/v1/ping",
			map[string]string{"Host": host},
		); resp.status != http.StatusOK {
			t.Errorf("Host %s: status %d, want 200", host, resp.status)
		}
	}
}

func TestForeignOriginIsRefused(t *testing.T) {
	var reached atomic.Bool
	pu := newProxy(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached.Store(true) }), testUI)
	for _, origin := range []string{"http://evil.example", "http://localhost:8080", "https://localhost:47800", "null"} {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			for _, path := range []string{"/", "/api/v1/queue", "/desktop/spotify/state"} {
				resp := do(t, pu, method, path, map[string]string{"Origin": origin})
				if resp.status != http.StatusForbidden {
					t.Errorf("%s %s from %s: status %d, want 403", method, path, origin, resp.status)
				}
			}
		}
	}
	if reached.Load() {
		t.Error("a refused request reached the upstream")
	}
}

func TestOwnOriginIsRewritten(t *testing.T) {
	seen := make(chan [3]string, 1)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- [3]string{r.Host, r.Header.Get("Origin"), r.Header.Get("X-Forwarded-Proto")}
	}))
	t.Cleanup(up.Close)
	pu := newProxyTo(t, up.URL, testUI)
	target := strings.TrimPrefix(up.URL, "http://")

	resp := do(t, pu, http.MethodPost, "/api/v1/queue", map[string]string{
		"Origin": ownOrigin, "X-Forwarded-Proto": "https",
	})
	if resp.status != http.StatusOK {
		t.Fatalf("status %d, want 200", resp.status)
	}
	got := <-seen
	host, origin, fwd := got[0], got[1], got[2]
	if host != target || origin != up.URL {
		t.Errorf("upstream saw Host %q Origin %q, want %q and %q", host, origin, target, up.URL)
	}
	if fwd != "" {
		t.Errorf("upstream saw X-Forwarded-Proto %q, want none", fwd)
	}

	do(t, pu, http.MethodGet, "/api/v1/queue", nil)
	got = <-seen
	host, origin = got[0], got[1]
	if origin != "" || host != target {
		t.Errorf("without Origin, upstream saw Host %q Origin %q, want %q and none", host, origin, target)
	}
}

func TestUpstreamPaths(t *testing.T) {
	pu := newProxy(t, okUpstream(), testUI)
	for _, path := range []string{"/api/v1/albums", "/art/1", "/stream/1", "/healthz"} {
		if got := do(t, pu, http.MethodGet, path, nil).body; got != "upstream "+path {
			t.Errorf("%s: body %q, want the upstream's", path, got)
		}
	}
	for _, path := range []string{"/api", "/artists", "/healthz/x"} {
		if got := do(t, pu, http.MethodGet, path, nil).body; strings.HasPrefix(got, "upstream") {
			t.Errorf("%s: proxied, want the UI", path)
		}
	}
}

func TestWebSocket(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// No OriginPatterns: Accept refuses an Origin whose host isn't the request's Host, as in
		// Brassy with logins on.
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.CloseNow() }()
		typ, msg, err := conn.Read(r.Context())
		if err != nil {
			return
		}
		_ = conn.Write(r.Context(), typ, append([]byte("echo "), msg...))
	}))
	t.Cleanup(up.Close)
	pu := newProxyTo(t, up.URL, testUI)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	conn, resp, err := websocket.Dial(ctx, "ws://"+pu.Host+"/api/v1/events", &websocket.DialOptions{
		Host:       "localhost:" + strconv.Itoa(testPort),
		HTTPHeader: http.Header{"Origin": {ownOrigin}},
	})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.CloseNow() }()
	if err := conn.Write(ctx, websocket.MessageText, []byte("hi")); err != nil {
		t.Fatal(err)
	}
	_, msg, err := conn.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if string(msg) != "echo hi" {
		t.Errorf("got %q, want %q", msg, "echo hi")
	}
}

func TestCookiesAndLocation(t *testing.T) {
	var target string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{
			Name: "brassy_session", Value: "abc", Path: "/",
			Domain: "music.example", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode,
		})
		http.SetCookie(w, &http.Cookie{Name: "other", Value: "x"})
		switch r.URL.Path {
		case "/api/own":
			w.Header().Set("Location", target+"/api/v1/next?a=1")
		case "/api/foreign":
			w.Header().Set("Location", "http://other.example/x")
		case "/api/relative":
			w.Header().Set("Location", "/api/v1/next")
		}
		w.WriteHeader(http.StatusFound)
	}))
	t.Cleanup(up.Close)
	target = up.URL
	pu := newProxyTo(t, up.URL, testUI)

	resp := do(t, pu, http.MethodGet, "/api/own", nil)
	cookies := resp.header.Values("Set-Cookie")
	want := []string{"brassy_session=abc; Path=/; HttpOnly; SameSite=Lax", "other=x"}
	if strings.Join(cookies, "\n") != strings.Join(want, "\n") {
		t.Errorf("Set-Cookie %q, want %q", cookies, want)
	}
	if got := resp.header.Get("Location"); got != ownOrigin+"/api/v1/next?a=1" {
		t.Errorf("Location %q, want it on the proxy", got)
	}

	resp = do(t, pu, http.MethodGet, "/api/own", map[string]string{"Host": "127.0.0.1:47800"})
	if got := resp.header.Get("Location"); got != "http://127.0.0.1:47800/api/v1/next?a=1" {
		t.Errorf("Location %q, want it on the requested host", got)
	}
	for path, want := range map[string]string{"/api/foreign": "http://other.example/x", "/api/relative": "/api/v1/next"} {
		if got := do(t, pu, http.MethodGet, path, nil).header.Get("Location"); got != want {
			t.Errorf("%s: Location %q, want %q unchanged", path, got, want)
		}
	}
}

func TestMetaIsInjected(t *testing.T) {
	pu := newProxy(t, okUpstream(), testUI)
	meta := `<meta name="brassy-desktop-player" content="slimproto:02:00:00:00:00:01"></head>`
	for _, path := range []string{"/", "/index.html", "/albums/12", "/folders/1/Mr. Bungle"} {
		resp := do(t, pu, http.MethodGet, path, nil)
		if got := resp.body; resp.status != http.StatusOK || !strings.Contains(got, meta) {
			t.Errorf("%s: status %d, body %q, want the meta before </head>", path, resp.status, got)
		}
	}
	if got := do(t, pu, http.MethodGet, "/assets/app.js", nil).body; got != assetJS {
		t.Errorf("/assets/app.js: %q, want it unchanged", got)
	}
	if resp := do(t, pu, http.MethodGet, "/assets/missing.js", nil); resp.status != http.StatusNotFound {
		t.Errorf("/assets/missing.js: status %d, want 404", resp.status)
	}
}

func TestMetaIsEscaped(t *testing.T) {
	u, _ := url.Parse("http://192.168.1.10:8080")
	srv := httptest.NewServer(connected(u, testUI, `a"><script>`))
	t.Cleanup(srv.Close)
	pu, _ := url.Parse(srv.URL)
	got := do(t, pu, http.MethodGet, "/", nil).body
	if strings.Contains(got, "<script>") || !strings.Contains(got, `content="a&#34;&gt;&lt;script&gt;"`) {
		t.Errorf("body %q, want the player id escaped", got)
	}
}

func TestVersionMeta(t *testing.T) {
	u, _ := url.Parse("http://192.168.1.10:8080")
	px := New(testUI, Meta{PlayerID: testPlayer, Version: `v1.2.0 (abc1234) <b>`}, testPort, setupPage)
	px.SetTarget(u)
	srv := httptest.NewServer(px)
	t.Cleanup(srv.Close)
	pu, _ := url.Parse(srv.URL)
	got := do(t, pu, http.MethodGet, "/", nil).body
	want := `<meta name="brassy-desktop-version" content="v1.2.0 (abc1234) &lt;b&gt;">` +
		`<meta name="brassy-desktop-player" content="slimproto:02:00:00:00:00:01"></head>`
	if !strings.Contains(got, want) {
		t.Errorf("body %q, want the escaped version meta before the player meta", got)
	}
}

// The built UI is what the app embeds; its index.html must take the meta too. The other tests
// cover the proxy with an in-memory UI, so a tree without web/dist/app skips only this one.
func TestBuiltUIGetsMeta(t *testing.T) {
	ui := web.Assets()
	if ui == nil {
		t.Skip("web/dist/app is not built; run pnpm -C web build")
	}
	u, _ := url.Parse("http://192.168.1.10:8080")
	srv := httptest.NewServer(connected(u, ui, testPlayer))
	t.Cleanup(srv.Close)
	pu, _ := url.Parse(srv.URL)
	got := do(t, pu, http.MethodGet, "/", nil).body
	if !strings.Contains(got, `<meta name="brassy-desktop-player" content="slimproto:02:00:00:00:00:01"></head>`) {
		t.Errorf("the built index.html did not get the meta: %q", got)
	}
}

func TestUpstreamDown(t *testing.T) {
	up := httptest.NewServer(http.NotFoundHandler())
	target := up.URL
	up.Close()
	pu := newProxyTo(t, target, testUI)
	if resp := do(t, pu, http.MethodGet, "/api/v1/ping", nil); resp.status != http.StatusBadGateway {
		t.Errorf("status %d, want 502", resp.status)
	}
	if resp := do(t, pu, http.MethodGet, "/", nil); resp.status != http.StatusOK {
		t.Errorf("UI status %d, want 200 while Brassy is down", resp.status)
	}
}

func TestBeforeTargetIsSet(t *testing.T) {
	px := New(testUI, Meta{PlayerID: testPlayer}, testPort, setupPage)
	srv := httptest.NewServer(px)
	t.Cleanup(srv.Close)
	pu, _ := url.Parse(srv.URL)

	for _, path := range []string{"/", "/albums/1", "/desktop/status"} {
		if got := do(t, pu, http.MethodGet, path, nil); got.status != http.StatusOK || got.body != "setup "+path {
			t.Errorf("%s: %d %q, want the setup page", path, got.status, got.body)
		}
	}
	if got := do(t, pu, http.MethodGet, "/api/v1/ping", nil); got.status != http.StatusServiceUnavailable {
		t.Errorf("/api/v1/ping: status %d, want 503", got.status)
	}
	if got := do(
		t,
		pu,
		http.MethodPost,
		"/desktop/connect",
		map[string]string{"Origin": "http://evil.example"},
	); got.status != http.StatusForbidden {
		t.Errorf("foreign origin to /desktop/connect: status %d, want 403", got.status)
	}

	up := httptest.NewServer(okUpstream())
	t.Cleanup(up.Close)
	u, _ := url.Parse(up.URL)
	px.SetTarget(u)
	if got := do(t, pu, http.MethodGet, "/", nil); !strings.Contains(got.body, "<title>Brassy</title>") {
		t.Errorf("/ after SetTarget: %q, want the UI", got.body)
	}
	if got := do(t, pu, http.MethodGet, "/api/v1/ping", nil); got.body != "upstream /api/v1/ping" {
		t.Errorf("/api/v1/ping after SetTarget: %q", got.body)
	}
	if got := do(t, pu, http.MethodGet, "/desktop/status", nil); got.body != "setup /desktop/status" {
		t.Errorf("/desktop/status after SetTarget: %q, want the setup handler", got.body)
	}
}

func TestServeUIWithoutTarget(t *testing.T) {
	px := New(testUI, Meta{PlayerID: testPlayer}, testPort, setupPage)
	px.ServeUI()
	srv := httptest.NewServer(px)
	t.Cleanup(srv.Close)
	pu, _ := url.Parse(srv.URL)

	if got := do(t, pu, http.MethodGet, "/spotify", nil); !strings.Contains(got.body, "<title>Brassy</title>") {
		t.Errorf("/spotify: %q, want the UI", got.body)
	}
	if got := do(t, pu, http.MethodGet, "/desktop/connect", nil); got.body != "setup /desktop/connect" {
		t.Errorf("/desktop/connect: %q, want the setup page", got.body)
	}
	if got := do(t, pu, http.MethodGet, "/api/v1/ping", nil); got.status != http.StatusServiceUnavailable {
		t.Errorf("/api/v1/ping: status %d, want 503", got.status)
	}
}
