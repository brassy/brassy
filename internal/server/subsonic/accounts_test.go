package subsonic

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rs/zerolog"

	"github.com/tallica/music-server/internal/auth"
	"github.com/tallica/music-server/internal/netutil"
	"github.com/tallica/music-server/internal/store"
)

// The example from the Subsonic API documentation: password "sesame", salt "c19b2d".
func TestPasswordMatchesSpecExample(t *testing.T) {
	if !passwordMatches("sesame", "", "26719a1196d2a940705a59634eb18eab", "c19b2d") {
		t.Error("the documented token does not match")
	}
	if !passwordMatches("sesame", "", "26719A1196D2A940705A59634EB18EAB", "c19b2d") {
		t.Error("an upper-case token does not match")
	}
	if !passwordMatches("sesame", "enc:736573616d65", "", "") || !passwordMatches("sesame", "sesame", "", "") {
		t.Error("the documented password forms do not match")
	}
	for _, c := range [][3]string{{"", "26719a1196d2a940705a59634eb18eab", "c19b2e"}, {"enc:zz", "", ""}, {"", "", ""}, {"sesamE", "", ""}} {
		if passwordMatches("sesame", c[0], c[1], c[2]) {
			t.Errorf("%q matched", c)
		}
	}
}

type accountsFixture struct {
	*testServer
	svc     *auth.Service
	limiter *auth.LoginLimiter
	admin   auth.User
	ann     auth.User
	appPass string // ann's app password
	token   string // admin's API token
}

// newAccountsServer is the test server with logins by account: an admin with an API token, and
// a plain user, ann, with an app password.
func newAccountsServer(t *testing.T) *accountsFixture {
	t.Helper()
	ctx := context.Background()
	f := &accountsFixture{limiter: auth.NewLoginLimiter(nil)}
	f.testServer = newTestServer(t, func(api *API, db *store.DB) {
		f.svc = auth.New(db, auth.WithParams(auth.Params{Memory: 64, Time: 1, Threads: 1, SaltLen: 16, KeyLen: 32}))
		if _, err := f.svc.LoadKey(ctx, filepath.Join(t.TempDir(), auth.KeyFile)); err != nil {
			t.Fatal(err)
		}
		var err error
		if f.admin, err = f.svc.CreateUser(ctx, "admin", "correct horse admin", true); err != nil {
			t.Fatal(err)
		}
		if f.ann, err = f.svc.CreateUser(ctx, "Ann", "correct horse ann", false); err != nil {
			t.Fatal(err)
		}
		if f.appPass, _, err = f.svc.CreateAppPassword(ctx, f.ann.ID, "Substreamer"); err != nil {
			t.Fatal(err)
		}
		if f.token, _, err = f.svc.CreateToken(ctx, f.admin.ID, "Feishin"); err != nil {
			t.Fatal(err)
		}
		clientIP, _ := netutil.NewClientIP(nil)
		api.Accounts = &Accounts{Service: f.svc, Limiter: f.limiter, ClientIP: clientIP, Log: zerolog.Nop()}
	})
	return f
}

func TestAccountLogins(t *testing.T) {
	f := newAccountsServer(t)
	sum := md5.Sum([]byte(f.appPass + "abc"))
	token := hex.EncodeToString(sum[:])
	cases := []struct {
		name string
		q    url.Values
		code float64
	}{
		{"app password", url.Values{"u": {"ann"}, "p": {f.appPass}}, -1},
		{"hex app password", url.Values{"u": {"ANN"}, "p": {"enc:" + hex.EncodeToString([]byte(f.appPass))}}, -1},
		{"token and salt", url.Values{"u": {"Ann"}, "t": {token}, "s": {"abc"}}, -1},
		{"API token", url.Values{"apiKey": {f.token}}, -1},
		{"account password", url.Values{"u": {"ann"}, "p": {"correct horse ann"}}, codeWrongCredentials},
		{"another user's app password", url.Values{"u": {"admin"}, "p": {f.appPass}}, codeWrongCredentials},
		{"unknown user", url.Values{"u": {"nobody"}, "p": {f.appPass}}, codeWrongCredentials},
		{"wrong salt", url.Values{"u": {"ann"}, "t": {token}, "s": {"abd"}}, codeWrongCredentials},
		{"configured credentials", url.Values{"u": {"admin"}, "p": {"sesame"}}, codeWrongCredentials},
		{"configured API key", url.Values{"apiKey": {"key123"}}, codeInvalidAPIKey},
		{"API token and user", url.Values{"apiKey": {f.token}, "u": {"admin"}}, codeConflictingAuth},
	}
	for _, tc := range cases {
		tc.q.Set("f", "json")
		r := f.raw("ping", tc.q)
		if got := errCode(r); got != tc.code {
			t.Errorf("%s: code %v, want %v", tc.name, got, tc.code)
		}
	}
	// Use of the app password is recorded.
	aps, err := f.svc.AppPasswords(context.Background(), f.ann.ID)
	if err != nil || len(aps) != 1 || aps[0].LastUsedAt == nil {
		t.Errorf("app passwords after use: %+v, %v", aps, err)
	}
}

func TestAccountRoles(t *testing.T) {
	f := newAccountsServer(t)
	ann := url.Values{"u": {"ann"}, "p": {f.appPass}, "f": {"json"}}
	r := okResp(t, f.raw("getUser", ann))
	if u := obj(r, "user"); u["username"] != "Ann" || u["adminRole"] != false || u["settingsRole"] != false {
		t.Errorf("ann = %v", u)
	}
	if code := errCode(f.raw("startScan", ann)); code != codeNotAuthorized {
		t.Errorf("plain user startScan code = %v", code)
	}
	admin := url.Values{"apiKey": {f.token}, "f": {"json"}}
	if u := obj(okResp(t, f.raw("getUser", admin)), "user"); u["username"] != "admin" || u["adminRole"] != true {
		t.Errorf("admin = %v", u)
	}
}

func TestAccountLoginLimits(t *testing.T) {
	f := newAccountsServer(t)
	wrong := url.Values{"u": {"ann"}, "p": {"nope"}, "f": {"json"}}
	for range auth.LoginLimitIPUser {
		if code := errCode(f.raw("ping", wrong)); code != codeWrongCredentials {
			t.Fatalf("failure code = %v", code)
		}
	}
	// Now even the right app password waits, from this IP.
	r := f.raw("ping", url.Values{"u": {"ann"}, "p": {f.appPass}, "f": {"json"}})
	if e, _ := r["error"].(map[string]any); errCode(r) != codeGeneric || !strings.Contains(e["message"].(string), "Too many failed logins") {
		t.Fatalf("after the limit: %v", r)
	}
	// Other users from the same IP still get in, until the per-IP limit.
	okResp(t, f.raw("ping", url.Values{"apiKey": {f.token}, "f": {"json"}}))
	// Wrong API keys count too.
	for range auth.LoginLimitIP {
		f.raw("ping", url.Values{"apiKey": {"musicd_wrong"}, "f": {"json"}})
	}
	if code := errCode(f.raw("ping", url.Values{"apiKey": {f.token}, "f": {"json"}})); code != codeGeneric {
		t.Errorf("after %d wrong API keys, code = %v", auth.LoginLimitIP, code)
	}
}
