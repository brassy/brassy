package rest

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/brassy/brassy/internal/auth"
	"github.com/brassy/brassy/internal/events"
	"github.com/brassy/brassy/internal/netutil"
)

// client is an HTTP client with a cookie jar that sends what a browser sends for same-origin requests.
type client struct {
	t      *testing.T
	s      *testServer
	client *http.Client
	// site is the Sec-Fetch-Site header to send ("" sends none).
	site string
	// header is added to every request.
	header http.Header
}

func newBrowser(t *testing.T, s *testServer) *client {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	return &client{t: t, s: s, client: &http.Client{Jar: jar}, site: "same-origin", header: http.Header{}}
}

type result struct {
	status int
	header http.Header
	body   map[string]any
}

func (r result) code() string {
	if e, ok := r.body["error"].(map[string]any); ok {
		c, _ := e["code"].(string)
		return c
	}
	return ""
}

func (b *client) do(method, path string, body any) result {
	b.t.Helper()
	var rd io.Reader
	if body != nil {
		buf, _ := json.Marshal(body)
		rd = bytes.NewReader(buf)
	}
	req, _ := http.NewRequest(method, b.s.URL+Prefix+path, rd)
	maps.Copy(req.Header, b.header)
	if b.site != "" {
		req.Header.Set("Sec-Fetch-Site", b.site)
	}
	resp, err := b.client.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(data, &out)
	return result{resp.StatusCode, resp.Header, out}
}

func (b *client) want(method, path string, body any, status int) result {
	b.t.Helper()
	r := b.do(method, path, body)
	if r.status != status {
		b.t.Fatalf("%s %s: status %d, want %d: %v", method, path, r.status, status, r.body)
	}
	return r
}

func TestAuthOff(t *testing.T) {
	s := newTestServer(t)
	b := newBrowser(t, s)
	if r := b.want("GET", "/auth/status", nil, 200); r.body["enabled"] != false {
		t.Fatalf("status = %v", r.body)
	}
	if r := b.want("POST", "/auth/login", credentials{"a", "b"}, 404); r.code() != "auth_disabled" {
		t.Fatalf("login = %v", r.body)
	}
	b.want("GET", "/me", nil, 404)
	b.site = "cross-site" // no cross-origin check while logins are off, as before
	b.want("PUT", "/settings", map[string]any{}, 200)
}

func TestSetup(t *testing.T) {
	s := newTestServerAuth(t)
	b := newBrowser(t, s)
	if r := b.want("GET", "/auth/status", nil, 200); r.body["enabled"] != true || r.body["setup"] != true {
		t.Fatalf("status = %v", r.body)
	}
	if r := b.want("GET", "/albums", nil, 401); r.code() != "setup_required" {
		t.Fatalf("albums = %v", r.body)
	}
	if r := b.want("POST", "/auth/login", credentials{"admin", "whatever pw"}, 401); r.code() != "setup_required" {
		t.Fatalf("login = %v", r.body)
	}
	body := map[string]string{"code": "WRONGCOD", "username": "admin", "password": "correct horse battery"}
	if r := b.want("POST", "/auth/setup", body, 401); r.code() != "wrong_setup_code" {
		t.Fatalf("wrong code = %v", r.body)
	}
	code := s.au.SetupCode()
	body["code"] = strings.ToLower(code[:4]) + " " + code[4:] // case and spaces do not matter
	body["password"] = "password"
	if r := b.want(
		"POST",
		"/auth/setup",
		body,
		400,
	); !strings.Contains(
		r.body["error"].(map[string]any)["message"].(string),
		"common",
	) {
		t.Fatalf("weak password = %v", r.body)
	}
	body["password"] = "correct horse battery"
	if r := b.want("POST", "/auth/setup", body, 200); r.body["admin"] != true {
		t.Fatalf("setup = %v", r.body)
	}
	// The setup logged the browser in, and it cannot be repeated.
	if r := b.want("GET", "/me", nil, 200); r.body["username"] != "admin" {
		t.Fatalf("me = %v", r.body)
	}
	if r := b.want("POST", "/auth/setup", body, 409); r.code() != "setup_done" {
		t.Fatalf("second setup = %v", r.body)
	}
}

// newAuthServer returns a server with logins on, an admin "admin" and a user "bob".
func newAuthServer(t *testing.T) *testServer {
	t.Helper()
	s := newTestServerAuth(t)
	ctx := context.Background()
	if _, err := s.au.Service.CreateUser(ctx, "admin", "correct horse battery", true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.au.Service.CreateUser(ctx, "bob", "bob's long password", false); err != nil {
		t.Fatal(err)
	}
	return s
}

func login(t *testing.T, s *testServer, user, password string) *client {
	t.Helper()
	b := newBrowser(t, s)
	b.want("POST", "/auth/login", credentials{user, password}, 204)
	return b
}

func TestLoginAndCookie(t *testing.T) {
	s := newAuthServer(t)
	b := newBrowser(t, s)
	if r := b.want("GET", "/albums", nil, 401); r.code() != "unauthorized" {
		t.Fatalf("albums = %v", r.body)
	}
	if r := b.want("POST", "/auth/login", credentials{"bob", "wrong password"}, 401); r.code() != "unauthorized" {
		t.Fatalf("wrong password = %v", r.body)
	}
	r := b.want("POST", "/auth/login", credentials{"BOB", "bob's long password"}, 204)
	var cookie *http.Cookie
	for _, c := range (&http.Response{Header: r.header}).Cookies() {
		cookie = c
	}
	if cookie == nil || !cookie.HttpOnly || cookie.Secure || cookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("cookie = %+v", cookie)
	}
	for _, h := range []string{"Content-Security-Policy", "X-Frame-Options", "Cache-Control"} {
		if r.header.Get(h) == "" {
			t.Errorf("no %s header", h)
		}
	}
	if r := b.want("GET", "/auth/status", nil, 200); r.body["user"].(map[string]any)["username"] != "bob" {
		t.Fatalf("status = %v", r.body)
	}
	b.want("GET", "/albums", nil, 200)

	b.want("POST", "/auth/logout", nil, 204)
	b.want("GET", "/albums", nil, 401)

	// Behind an HTTPS proxy, the cookie is Secure.
	b2 := newBrowser(t, s)
	b2.header.Set("X-Forwarded-Proto", "https")
	r = b2.want("POST", "/auth/login", credentials{"bob", "bob's long password"}, 204)
	if c := (&http.Response{Header: r.header}).Cookies(); len(c) != 1 || !c[0].Secure {
		t.Fatalf("cookie over https = %+v", c)
	}
}

// A session token the browser already has (planted by someone else, say) is ended by a login,
// never promoted.
func TestLoginReplacesSession(t *testing.T) {
	s := newAuthServer(t)
	b := login(t, s, "bob", "bob's long password")
	u, _ := url.Parse(s.URL)
	old := b.client.Jar.Cookies(u)
	b.want("POST", "/auth/login", credentials{"bob", "bob's long password"}, 204)
	if now := b.client.Jar.Cookies(u); len(old) != 1 || len(now) != 1 || now[0].Value == old[0].Value {
		t.Fatalf("cookies before %v, after %v", old, now)
	}
	b.want("GET", "/albums", nil, 200)
	stale := newBrowser(t, s)
	stale.header.Set("Cookie", old[0].Name+"="+old[0].Value)
	stale.want("GET", "/albums", nil, 401)
}

func TestCrossOrigin(t *testing.T) {
	s := newAuthServer(t)
	b := login(t, s, "admin", "correct horse battery")
	b.site = "cross-site"
	if r := b.want("POST", "/playlists", map[string]any{"name": "x"}, 403); r.code() != "forbidden" {
		t.Fatalf("cross-site POST = %v", r.body)
	}
	b.want("GET", "/albums", nil, 200) // safe methods are not checked
	// A cross-site page cannot log a browser in either.
	fresh := newBrowser(t, s)
	fresh.site = "cross-site"
	fresh.want("POST", "/auth/login", credentials{"bob", "bob's long password"}, 403)
	// Clients that are not browsers send neither Sec-Fetch-Site nor Origin.
	b.site = ""
	b.want("POST", "/playlists", map[string]any{"name": "x"}, 201)
	// A browser without Sec-Fetch-Site falls back to Origin, which must match the host.
	b.header.Set("Origin", "http://evil.example")
	b.want("POST", "/playlists", map[string]any{"name": "y"}, 403)
	b.header.Set("Origin", s.URL)
	b.want("POST", "/playlists", map[string]any{"name": "y"}, 201)
}

func TestAPITokens(t *testing.T) {
	s := newAuthServer(t)
	b := login(t, s, "bob", "bob's long password")
	r := b.want("POST", "/me/tokens", nameBody{"script"}, 201)
	secret, _ := r.body["secret"].(string)
	if !strings.HasPrefix(secret, "brassy_") {
		t.Fatalf("token = %v", r.body)
	}
	if list := b.want("GET", "/me/tokens", nil, 200).body["items"].([]any); len(list) != 1 ||
		list[0].(map[string]any)["secret"] != nil {
		t.Fatalf("list shows secrets: %v", list)
	}

	api := newBrowser(t, s)
	api.site = "cross-site" // bearer requests are exempt from the cross-origin check
	api.header.Set("Authorization", "Bearer "+secret)
	api.want("GET", "/albums", nil, 200)
	api.want("POST", "/playlists", map[string]any{"name": "from a script"}, 201)
	if r := api.do("GET", "/albums", nil); len((&http.Response{Header: r.header}).Cookies()) != 0 {
		t.Error("a token request got a cookie")
	}
	api.header.Set("Authorization", "Bearer brassy_wrong")
	if r := api.want("GET", "/albums", nil, 401); r.code() != "unauthorized" {
		t.Fatalf("bad token = %v", r.body)
	}

	b.want("DELETE", "/me/tokens/"+jsonNum(r.body["id"].(float64)), nil, 204)
	api.header.Set("Authorization", "Bearer "+secret)
	api.want("GET", "/albums", nil, 401)
}

func TestRoles(t *testing.T) {
	s := newAuthServer(t)
	bob := login(t, s, "bob", "bob's long password")
	for _, c := range []struct{ method, path string }{
		{"PUT", "/settings"}, {"PATCH", "/roots/1"}, {"POST", "/scan"}, {"GET", "/system"}, {"GET", "/users"}, {"POST", "/users"},
	} {
		if r := bob.do(c.method, c.path, map[string]any{}); r.status != 403 || r.code() != "forbidden" {
			t.Errorf("bob %s %s = %d %v", c.method, c.path, r.status, r.body)
		}
	}
	bob.want("GET", "/settings", nil, 200)
	bob.want("GET", "/scan", nil, 200)
	admin := login(t, s, "admin", "correct horse battery")
	admin.want("GET", "/system", nil, 200)
}

func TestLoginRateLimit(t *testing.T) {
	s := newAuthServer(t)
	b := newBrowser(t, s)
	for range 10 {
		b.want("POST", "/auth/login", credentials{"bob", "wrong password"}, 401)
	}
	r := b.want("POST", "/auth/login", credentials{"bob", "bob's long password"}, 429)
	if r.code() != "too_many_attempts" || r.header.Get("Retry-After") == "" {
		t.Fatalf("limited = %v %v", r.body, r.header)
	}
	// The same IP may still log in as someone else; another IP may log in as bob.
	b.want("POST", "/auth/login", credentials{"admin", "correct horse battery"}, 204)
	other := newBrowser(t, s)
	other.header.Set("X-Forwarded-For", "198.51.100.7") // the test client counts as a trusted proxy
	other.want("POST", "/auth/login", credentials{"bob", "bob's long password"}, 204)
}

// 60 wrong logins that all pass Check before any is counted get no more than 10 answers.
func TestParallelWrongLogins(t *testing.T) {
	s := newAuthServer(t)
	const attempts = auth.LoginLimitIP + 10
	var checked, done sync.WaitGroup
	checked.Add(attempts)
	s.au.afterCheck = func() { checked.Done(); checked.Wait() }
	var wrong, limited atomic.Int32
	for range attempts {
		done.Go(func() {
			r := newBrowser(t, s).do("POST", "/auth/login", credentials{"bob", "wrong password"})
			switch {
			case r.status == 401:
				wrong.Add(1)
			case r.status == 429 && r.code() == "too_many_attempts" && r.header.Get("Retry-After") != "":
				limited.Add(1)
			default:
				t.Errorf("status %d: %v", r.status, r.body)
			}
		})
	}
	done.Wait()
	if wrong.Load() != auth.LoginLimitIPUser || limited.Load() != attempts-auth.LoginLimitIPUser {
		t.Errorf("%d answers and %d refusals, want %d answers", wrong.Load(), limited.Load(), auth.LoginLimitIPUser)
	}
	s.au.afterCheck = nil
	login(t, s, "admin", "correct horse battery") // guesses at bob did not use up the IP's count
}

// useUpLimit makes parallel attempts use up the limit for username after a request's Check.
func useUpLimit(s *testServer, username string) {
	s.au.afterCheck = func() {
		for range auth.LoginLimitIPUser {
			s.au.Limiter.Fail(netip.MustParseAddr("127.0.0.1"), username)
		}
	}
}

func TestRightLoginOverLimit(t *testing.T) {
	s := newAuthServer(t)
	useUpLimit(s, "bob")
	b := newBrowser(t, s)
	r := b.want("POST", "/auth/login", credentials{"bob", "bob's long password"}, 429)
	if c := (&http.Response{Header: r.header}).Cookies(); len(c) != 0 || r.header.Get("Retry-After") == "" {
		t.Fatalf("cookies %v, headers %v", c, r.header)
	}
}

func TestSetupOverLimit(t *testing.T) {
	s := newTestServerAuth(t)
	useUpLimit(s, "admin")
	newBrowser(t, s).want("POST", "/auth/setup",
		map[string]string{"code": s.au.SetupCode(), "username": "admin", "password": "correct horse battery"}, 429)
	if n, err := s.au.Service.UserCount(context.Background()); n != 0 || err != nil {
		t.Fatalf("%d accounts, %v", n, err)
	}
}

func TestChangePasswordOverLimit(t *testing.T) {
	s := newAuthServer(t)
	b := login(t, s, "bob", "bob's long password")
	useUpLimit(s, "bob")
	for _, body := range []map[string]string{
		{"current": "bob's long password", "new": "a new password"},
		{"current": "bob's long password", "new": "short"}, // no hint that only the new one is refused
		{"current": "nope", "new": "a new password"},
	} {
		s.au.Limiter = auth.NewLoginLimiter(nil)
		if r := b.want("PUT", "/me/password", body, 429); r.code() != "too_many_attempts" {
			t.Errorf("%v: %v", body, r.body)
		}
	}
	s.au.afterCheck = nil
	s.au.Limiter = auth.NewLoginLimiter(nil)
	login(t, s, "bob", "bob's long password")
}

func TestChangePassword(t *testing.T) {
	s := newAuthServer(t)
	b1 := login(t, s, "bob", "bob's long password")
	b2 := login(t, s, "bob", "bob's long password")
	if list := b1.want("GET", "/me/sessions", nil, 200).body["items"].([]any); len(list) != 2 {
		t.Fatalf("sessions = %v", list)
	}
	if r := b1.want(
		"PUT",
		"/me/password",
		map[string]string{"current": "nope", "new": "a new password"},
		403,
	); r.code() != "wrong_password" {
		t.Fatalf("wrong current = %v", r.body)
	}
	b1.want("PUT", "/me/password", map[string]string{"current": "bob's long password", "new": "a new password"}, 204)
	b1.want("GET", "/me", nil, 200) // this session stays
	b2.want("GET", "/me", nil, 401) // the other one ended
	list := b1.want("GET", "/me/sessions", nil, 200).body["items"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["current"] != true {
		t.Fatalf("sessions after change = %v", list)
	}
	login(t, s, "bob", "a new password")
}

func TestUserManagement(t *testing.T) {
	s := newAuthServer(t)
	admin := login(t, s, "admin", "correct horse battery")
	r := admin.want(
		"POST",
		"/users",
		map[string]any{"username": "carol", "password": "carol's password", "admin": false},
		201,
	)
	path := "/users/" + jsonNum(r.body["id"].(float64))
	admin.want("POST", "/users", map[string]any{"username": "CAROL", "password": "carol's password"}, 409)

	carol := login(t, s, "carol", "carol's password")
	// A refused password leaves the rename undone too.
	admin.want("PUT", path, map[string]any{"username": "caroline", "password": "short"}, 400)
	if r := carol.want("GET", "/me", nil, 200); r.body["username"] != "carol" {
		t.Fatalf("renamed despite the refused password: %v", r.body)
	}
	// A reset signs carol out everywhere.
	r = admin.want(
		"PUT",
		path,
		map[string]any{"username": "caroline", "password": "a fresh password", "admin": true},
		200,
	)
	if r.body["username"] != "caroline" || r.body["admin"] != true {
		t.Fatalf("update = %v", r.body)
	}
	carol.want("GET", "/me", nil, 401)

	// The last admin cannot be demoted or deleted.
	me := admin.want("GET", "/me", nil, 200).body
	adminPath := "/users/" + jsonNum(me["id"].(float64))
	admin.want("DELETE", path, nil, 204)
	if r := admin.want("PUT", adminPath, map[string]any{"admin": false}, 409); r.code() != "last_admin" {
		t.Fatalf("demote last admin = %v", r.body)
	}
	admin.want("DELETE", adminPath, nil, 409)
	if list := admin.want("GET", "/users", nil, 200).body["items"].([]any); len(list) != 2 {
		t.Fatalf("users = %v", list)
	}
}

func jsonNum(f float64) string {
	b, _ := json.Marshal(f)
	return string(b)
}

func TestAppPasswordEndpoints(t *testing.T) {
	s := newAuthServer(t)
	b := login(t, s, "bob", "bob's long password")
	r := b.want("POST", "/me/app-passwords", nameBody{"Substreamer"}, 201)
	if p, _ := r.body["secret"].(string); len(p) != 20 {
		t.Fatalf("app password = %v", r.body)
	}
	b.want("POST", "/me/app-passwords", nameBody{strings.Repeat("x", 101)}, 400)
	if list := b.want("GET", "/me/app-passwords", nil, 200).body["items"].([]any); len(list) != 1 {
		t.Fatalf("list = %v", list)
	}
	b.want("DELETE", "/me/app-passwords/"+jsonNum(r.body["id"].(float64)), nil, 204)
	b.want("DELETE", "/me/app-passwords/"+jsonNum(r.body["id"].(float64)), nil, 404)
}

func TestEventsNeedLogin(t *testing.T) {
	s := newAuthServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(s.URL, "http") + Prefix + "/events?client=c"
	_, resp, err := websocket.Dial(ctx, wsURL, nil)
	if resp != nil && resp.Body != nil {
		resp.Body.Close()
	}
	if err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous upgrade: %v %v", resp, err)
	}
	b := login(t, s, "bob", "bob's long password")
	conn, resp, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPClient: b.client})
	if err != nil {
		t.Fatalf("logged-in upgrade: %v", err)
	}
	if resp.Body != nil {
		resp.Body.Close()
	}
	_, msg, err := conn.Read(ctx)
	if err != nil || !strings.Contains(string(msg), "hello") {
		t.Fatalf("first message %q, %v", msg, err)
	}
	_ = conn.Close(websocket.StatusNormalClosure, "")
}

// openEvents connects to the event stream at base with c's login and reads the hello message.
func openEvents(t *testing.T, base, query string, c *client, opts websocket.DialOptions) *websocket.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	opts.HTTPClient, opts.HTTPHeader = c.client, c.header
	conn, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(base, "http")+Prefix+"/events?"+query, &opts)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Body != nil {
		resp.Body.Close()
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	if _, msg, err := conn.Read(ctx); err != nil || !strings.Contains(string(msg), `"hello"`) {
		t.Fatalf("first message %q, %v", msg, err)
	}
	return conn
}

// wantRevoked reads conn until it ends, which must happen within 2 s and with status 1008.
func wantRevoked(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for {
		if _, _, err := conn.Read(ctx); err != nil {
			if websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
				t.Fatalf("stream ended with %v, want status 1008", err)
			}
			return
		}
	}
}

// wantOpen checks that conn still gets events. It needs two, since a stream may write one that
// was already queued before it checks its login.
func wantOpen(t *testing.T, s *testServer, conn *websocket.Conn) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	s.api.Bus.Publish(events.Event{Type: "test"})
	s.api.Bus.Publish(events.Event{Type: "test"})
	for seen := 0; seen < 2; {
		_, msg, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("stream of a valid login ended: %v", err)
		}
		if strings.Contains(string(msg), `"type":"test"`) {
			seen++
		}
	}
}

// waitPlayer waits until the browser player id is online.
func waitPlayer(t *testing.T, s *testServer, id string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for s.api.Playback.Registry().Player(id) == nil {
		if time.Now().After(deadline) {
			t.Fatalf("player %s did not come online", id)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestEventsEndWithLogin(t *testing.T) {
	const password = "bob's long password"
	for _, tc := range []struct {
		name   string
		token  bool // the ended stream logs in with an API token instead of a session
		revoke func(t *testing.T, kept, gone, admin *client, tokenID string)
		// allEnd is set when bob's other session ends too.
		allEnd bool
	}{
		{name: "logout", revoke: func(_ *testing.T, _, gone, _ *client, _ string) {
			gone.want("POST", "/auth/logout", nil, 204)
		}},
		{name: "session deleted", revoke: func(t *testing.T, kept, _, _ *client, _ string) {
			t.Helper()
			for _, it := range kept.want("GET", "/me/sessions", nil, 200).body["items"].([]any) {
				if sess := it.(map[string]any); sess["current"] != true {
					kept.want("DELETE", "/me/sessions/"+jsonNum(sess["id"].(float64)), nil, 204)
					return
				}
			}
			t.Fatal("no other session listed")
		}},
		{name: "token deleted", token: true, revoke: func(_ *testing.T, kept, _, _ *client, tokenID string) {
			kept.want("DELETE", "/me/tokens/"+tokenID, nil, 204)
		}},
		{name: "password changed", revoke: func(_ *testing.T, kept, _, _ *client, _ string) {
			kept.want("PUT", "/me/password", map[string]string{"current": password, "new": "a new password"}, 204)
		}},
		{name: "user deleted", allEnd: true, revoke: func(t *testing.T, _, _, admin *client, _ string) {
			t.Helper()
			for _, it := range admin.want("GET", "/users", nil, 200).body["items"].([]any) {
				if u := it.(map[string]any); u["username"] == "bob" {
					admin.want("DELETE", "/users/"+jsonNum(u["id"].(float64)), nil, 204)
					return
				}
			}
			t.Fatal("bob is not listed")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newAuthServer(t)
			admin := login(t, s, "admin", "correct horse battery")
			kept := login(t, s, "bob", password)
			var gone *client
			var tokenID string
			if tc.token {
				r := kept.want("POST", "/me/tokens", nameBody{"script"}, 201)
				tokenID = jsonNum(r.body["id"].(float64))
				gone = newBrowser(t, s)
				gone.header.Set("Authorization", "Bearer "+r.body["secret"].(string))
			} else {
				gone = login(t, s, "bob", password)
			}
			adminConn := openEvents(t, s.URL, "client=admin", admin, websocket.DialOptions{})
			keptConn := openEvents(t, s.URL, "client=kept", kept, websocket.DialOptions{})
			goneConn := openEvents(t, s.URL, "client=gone&player=1", gone, websocket.DialOptions{})
			waitPlayer(t, s, "browser:gone")

			tc.revoke(t, kept, gone, admin, tokenID)
			wantRevoked(t, goneConn)
			if s.api.Playback.Registry().Player("browser:gone") != nil {
				t.Error("the player is still online after the stream ended")
			}
			if tc.allEnd {
				wantRevoked(t, keptConn)
			} else {
				wantOpen(t, s, keptConn)
			}
			wantOpen(t, s, adminConn)
		})
	}
}

// "brassyd user" revokes logins from another process, so only the keepalive can notice.
func TestEventsKeepaliveChecksLogin(t *testing.T) {
	s := newAuthServer(t)
	s.api.keepalive = 20 * time.Millisecond
	b := login(t, s, "bob", "bob's long password")
	pings := make(chan struct{})
	done := make(chan struct{})
	defer close(done)
	conn := openEvents(t, s.URL, "client=c", b, websocket.DialOptions{
		OnPingReceived: func(context.Context, []byte) bool {
			select {
			case pings <- struct{}{}:
			case <-done:
			}
			return true
		},
	})
	exec := func(q string) {
		t.Helper()
		if _, err := s.db.W.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	ended := make(chan error, 1)
	go func() {
		for {
			if _, _, err := conn.Read(context.Background()); err != nil {
				ended <- err
				return
			}
		}
	}()
	waitPing := func() {
		t.Helper()
		select {
		case <-pings:
		case err := <-ended:
			t.Fatalf("stream ended: %v", err)
		case <-time.After(2 * time.Second):
			t.Fatal("no keepalive ping")
		}
	}

	// A failing database is not a revoked login. The check runs before each ping, so the second
	// ping comes after a check that failed.
	exec(`ALTER TABLE login_session RENAME TO login_session_away`)
	waitPing()
	waitPing()
	exec(`ALTER TABLE login_session_away RENAME TO login_session`)

	exec(`DELETE FROM login_session`)
	timeout := time.After(2 * time.Second)
	for {
		select {
		case <-pings:
		case err := <-ended:
			if websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
				t.Fatalf("stream ended with %v, want status 1008", err)
			}
			return
		case <-timeout:
			t.Fatal("stream still open after its session was deleted")
		}
	}
}

// hijackHook runs before when a handler takes over the connection, which is during the upgrade.
type hijackHook struct {
	http.ResponseWriter
	before func()
}

func (h hijackHook) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h.before()
	return http.NewResponseController(h.ResponseWriter).Hijack()
}

func TestEventsLoginRevokedDuringUpgrade(t *testing.T) {
	s := newAuthServer(t)
	b := login(t, s, "bob", "bob's long password")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.Config.Handler.ServeHTTP(hijackHook{w, func() {
			if _, err := s.db.W.Exec(`DELETE FROM login_session`); err != nil {
				t.Error(err)
			}
		}}, r)
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+Prefix+"/events?client=c",
		&websocket.DialOptions{HTTPClient: b.client})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Body != nil {
		resp.Body.Close()
	}
	defer func() { _ = conn.CloseNow() }()
	if _, msg, err := conn.Read(ctx); websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
		t.Fatalf("first read = %q, %v; want status 1008", msg, err)
	}
}

func TestNoFraming(t *testing.T) {
	rec := httptest.NewRecorder()
	NoFraming(http.NotFoundHandler()).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Header().Get("X-Frame-Options") != "DENY" ||
		rec.Header().Get("Content-Security-Policy") != "frame-ancestors 'none'" {
		t.Fatalf("headers = %v", rec.Header())
	}
}

// An account created outside the API (brassyd user add) ends setup without a restart.
func TestSetupEndsWhenAccountAppears(t *testing.T) {
	s := newTestServerAuth(t)
	b := newBrowser(t, s)
	if r := b.want("GET", "/auth/status", nil, 200); r.body["setup"] != true {
		t.Fatalf("status = %v", r.body)
	}
	if _, err := s.au.Service.CreateUser(context.Background(), "admin", "correct horse battery", true); err != nil {
		t.Fatal(err)
	}
	if r := b.want("GET", "/auth/status", nil, 200); r.body["setup"] != false {
		t.Fatalf("status after the account = %v", r.body)
	}
	b.want("POST", "/auth/login", credentials{"admin", "correct horse battery"}, 204)
}

// X-Forwarded-Proto counts only from trusted proxies, like X-Forwarded-For.
func TestForwardedProtoNeedsTrustedProxy(t *testing.T) {
	trusting, _ := netutil.NewClientIP([]string{"192.0.2.1"})
	nobody, _ := netutil.NewClientIP(nil)
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "192.0.2.1:1"
	r.Header.Set("X-Forwarded-Proto", "https")
	if !(&Auth{ClientIP: trusting}).isHTTPS(r) {
		t.Error("trusted proxy's https ignored")
	}
	if (&Auth{ClientIP: nobody}).isHTTPS(r) {
		t.Error("https believed from an untrusted peer")
	}
}

func TestPasswordChangeResetsLimit(t *testing.T) {
	s := newAuthServer(t)
	b := login(t, s, "bob", "bob's long password")
	wrong := map[string]string{"current": "nope", "new": "a new password"}
	for range 9 {
		b.want("PUT", "/me/password", wrong, 403)
	}
	b.want("PUT", "/me/password", map[string]string{"current": "bob's long password", "new": "a new password"}, 204)
	for range 9 { // without the reset, the tenth failure overall would be limited
		b.want("PUT", "/me/password", wrong, 403)
	}
}

// With logins on, a page on another localhost port cannot open the event stream with the cookie.
func TestEventsOrigin(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	dial := func(s *testServer, c *http.Client) int {
		h := s.header()
		h.Set("Origin", "http://localhost:5173")
		conn, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(s.URL, "http")+Prefix+"/events?client=c",
			&websocket.DialOptions{HTTPHeader: h, HTTPClient: c})
		if resp != nil && resp.Body != nil {
			resp.Body.Close()
		}
		if err == nil {
			_ = conn.CloseNow()
			return 101
		}
		if resp == nil {
			t.Fatal(err)
		}
		return resp.StatusCode
	}
	if code := dial(newTestServer(t), nil); code != 101 {
		t.Errorf("logins off: localhost origin got %d, want 101 as before", code)
	}
	s := newAuthServer(t)
	b := login(t, s, "bob", "bob's long password")
	if code := dial(s, b.client); code != 403 {
		t.Errorf("logins on: localhost origin got %d, want 403", code)
	}
}
