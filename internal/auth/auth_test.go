package auth

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/tallica/music-server/internal/store"
)

// cheap makes hashing fast in tests.
var cheap = Params{Memory: 64, Time: 1, Threads: 1, SaltLen: 16, KeyLen: 32}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func newTest(t *testing.T) (*Service, *store.DB, *clock) {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	c := &clock{t: time.Unix(1_700_000_000, 0)}
	return New(db, WithParams(cheap), WithClock(c.now)), db, c
}

func mustUser(t *testing.T, s *Service, name string, admin bool) User {
	t.Helper()
	u, err := s.CreateUser(context.Background(), name, "correct horse "+name, admin)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestHasherRoundTrip(t *testing.T) {
	ctx := context.Background()
	h := NewHasher(cheap, 0)
	enc, err := h.Hash(ctx, "pässword")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(enc, "$argon2id$v=19$m=64,t=1,p=1$") {
		t.Fatalf("encoded = %q", enc)
	}
	if ok, rehash, err := h.Verify(ctx, "pässword", enc); !ok || rehash || err != nil {
		t.Fatalf("verify = %v %v %v", ok, rehash, err)
	}
	if ok, _, err := h.Verify(ctx, "password", enc); ok || err != nil {
		t.Fatalf("wrong password verified: %v %v", ok, err)
	}
	// Stronger parameters ask for a re-hash of a matching password.
	h2 := NewHasher(Params{Memory: 128, Time: 1, Threads: 1, SaltLen: 16, KeyLen: 32}, 0)
	if ok, rehash, _ := h2.Verify(ctx, "pässword", enc); !ok || !rehash {
		t.Fatalf("rehash not requested: %v %v", ok, rehash)
	}
}

// A known argon2id vector, cross-checked with OpenSSL:
//
//	openssl kdf -keylen 32 -kdfopt pass:password -kdfopt salt:somesalt -kdfopt iter:2 \
//	  -kdfopt memcost:65536 -kdfopt lanes:1 -kdfopt threads:1 ARGON2ID
func TestHasherKnownVector(t *testing.T) {
	const enc = "$argon2id$v=19$m=65536,t=2,p=1$c29tZXNhbHQ$CTFhFdXPJO1aFaMaO6Mm5c8y7cJHAph8ArZWb2GRPPc"
	ok, _, err := NewHasher(DefaultParams, 0).Verify(context.Background(), "password", enc)
	if !ok || err != nil {
		t.Fatalf("verify = %v, %v", ok, err)
	}
}

func TestDecodePHCRejectsMalformed(t *testing.T) {
	for _, s := range []string{
		"",
		"$argon2i$v=19$m=64,t=1,p=1$c2FsdA$aGFzaA",
		"$argon2id$v=16$m=64,t=1,p=1$c2FsdA$aGFzaA",
		"$argon2id$v=19$m=64,t=1$c2FsdA",
		"$argon2id$v=19$m=0,t=1,p=1$c2FsdA$aGFzaA",
		"$argon2id$v=19$m=99999999,t=1,p=1$c2FsdA$aGFzaA",
		"$argon2id$v=19$m=64,t=1,p=1,x=2$c2FsdA$aGFzaA",
		"$argon2id$v=19$m=64,t=1,p=1$!!$aGFzaA",
	} {
		if _, _, _, err := decodePHC(s); err == nil {
			t.Errorf("decodePHC(%q) accepted", s)
		}
	}
}

func TestHasherLimitsConcurrency(t *testing.T) {
	h := NewHasher(cheap, 2)
	var running, peak atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			h.slots <- struct{}{}
			n := running.Add(1)
			for {
				p := peak.Load()
				if n <= p || peak.CompareAndSwap(p, n) {
					break
				}
			}
			time.Sleep(5 * time.Millisecond)
			running.Add(-1)
			<-h.slots
		})
	}
	wg.Wait()
	if peak.Load() > 2 {
		t.Fatalf("peak concurrency = %d", peak.Load())
	}

	// A full Hasher gives up when the context ends.
	h.slots <- struct{}{}
	h.slots <- struct{}{}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if _, err := h.Hash(ctx, "whatever"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
}

func TestPolicy(t *testing.T) {
	for _, name := range []string{"", " alice", "bob ", "a\tb", strings.Repeat("x", 65), "\xff"} {
		if _, err := NormalizeUsername(name); err == nil {
			t.Errorf("username %q accepted", name)
		}
	}
	if n, err := NormalizeUsername("Zoé"); err != nil || n != "Zoé" {
		t.Errorf("NFC username = %q, %v", n, err)
	}
	refused := map[string]string{
		"short":                     "shorter",
		strings.Repeat("x", 1025):   "longer",
		"Alice123":                  "username", // the username, case-insensitively
		"password":                  "common",
		"Password1":                 "common",
		"\xffinvalid utf8 password": "UTF-8",
	}
	for pw, want := range refused {
		err := CheckPassword("alice123", pw)
		var pe *PolicyError
		if !errors.As(err, &pe) || !strings.Contains(pe.Msg, want) {
			t.Errorf("CheckPassword(%.20q) = %v, want %q", pw, err, want)
		}
	}
	for _, pw := range []string{"correct horse battery", "ŻółćGęślą", strings.Repeat("x", 1024)} {
		if err := CheckPassword("alice", pw); err != nil {
			t.Errorf("CheckPassword(%.20q) = %v", pw, err)
		}
	}
	if len(commonPasswords()) < 2000 {
		t.Errorf("common password list has %d entries", len(commonPasswords()))
	}
}

func TestUsers(t *testing.T) {
	ctx := context.Background()
	s, _, _ := newTest(t)
	admin := mustUser(t, s, "Admin", true)
	if _, err := s.CreateUser(ctx, "admin", "another password", false); !errors.Is(err, ErrUsernameTaken) {
		t.Fatalf("duplicate (case-insensitive) err = %v", err)
	}
	if _, err := s.CreateFirstAdmin(ctx, "second", "another password"); !errors.Is(err, ErrSetupDone) {
		t.Fatalf("CreateFirstAdmin err = %v", err)
	}
	bob := mustUser(t, s, "bob", false)

	if u, err := s.UserByName(ctx, "ADMIN"); err != nil || u.ID != admin.ID || !u.IsAdmin {
		t.Fatalf("UserByName = %+v, %v", u, err)
	}
	users, err := s.Users(ctx)
	if err != nil || len(users) != 2 || users[0].Username != "Admin" || users[1].Username != "bob" {
		t.Fatalf("Users = %+v, %v", users, err)
	}

	if _, err := s.Authenticate(ctx, "BOB", "correct horse bob"); err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	for _, c := range [][2]string{{"bob", "wrong password"}, {"nobody", "correct horse bob"}} {
		if _, err := s.Authenticate(ctx, c[0], c[1]); !errors.Is(err, ErrInvalidCredentials) {
			t.Errorf("Authenticate(%q) err = %v", c[0], err)
		}
	}

	// The last admin can be neither demoted nor deleted; once there is another, it can.
	if _, err := s.UpdateUser(ctx, admin.ID, UserUpdate{Admin: ptr(false)}, ""); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("demote last admin err = %v", err)
	}
	if err := s.DeleteUser(ctx, admin.ID); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("delete last admin err = %v", err)
	}
	if _, err := s.UpdateUser(ctx, bob.ID, UserUpdate{Admin: ptr(true)}, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteUser(ctx, admin.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteUser(ctx, admin.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete again err = %v", err)
	}

	if _, err := s.UpdateUser(ctx, bob.ID, UserUpdate{Username: ptr("robert")}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(ctx, "robert", "correct horse bob"); err != nil {
		t.Fatalf("after rename: %v", err)
	}
}

func TestFirstAdmin(t *testing.T) {
	ctx := context.Background()
	s, _, _ := newTest(t)
	var wg sync.WaitGroup
	var won atomic.Int32
	for i := range 4 {
		wg.Go(func() {
			if _, err := s.CreateFirstAdmin(ctx, "admin"+string(rune('a'+i)), "a fine password"); err == nil {
				won.Add(1)
			}
		})
	}
	wg.Wait()
	if n, _ := s.UserCount(ctx); won.Load() != 1 || n != 1 {
		t.Fatalf("winners = %d, users = %d", won.Load(), n)
	}
}

func TestRehashOnLogin(t *testing.T) {
	ctx := context.Background()
	s, db, _ := newTest(t)
	u := mustUser(t, s, "carol", false)
	var before string
	_ = db.R.QueryRow(`SELECT password_hash FROM user WHERE id = ?`, u.ID).Scan(&before)

	s.hasher = NewHasher(Params{Memory: 128, Time: 1, Threads: 1, SaltLen: 16, KeyLen: 32}, 0)
	if _, err := s.Authenticate(ctx, "carol", "correct horse carol"); err != nil {
		t.Fatal(err)
	}
	var after string
	_ = db.R.QueryRow(`SELECT password_hash FROM user WHERE id = ?`, u.ID).Scan(&after)
	if after == before || !strings.Contains(after, "m=128,") {
		t.Fatalf("not re-hashed: %q", after)
	}
	if _, err := s.Authenticate(ctx, "carol", "correct horse carol"); err != nil {
		t.Fatalf("after rehash: %v", err)
	}
}

// login runs a request through the session middleware that logs u in, and returns the cookie.
func login(t *testing.T, s *Service, u User) *http.Cookie {
	t.Helper()
	h := s.LoadAndSave(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := s.Login(r.Context(), u, "test-agent", "192.0.2.1"); err != nil {
			t.Error(err)
		}
	}), nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil))
	for _, c := range rec.Result().Cookies() {
		if c.Name == SessionCookie && c.Value != "" {
			return c
		}
	}
	t.Fatal("no session cookie")
	return nil
}

// whoami sends a request with cookie and returns the logged-in user and session ID.
func whoami(s *Service, cookie *http.Cookie) (u User, id string, err error) {
	h := s.LoadAndSave(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, err = s.SessionUser(r.Context())
		id = s.CurrentSessionID(r.Context())
	}), nil)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	req.AddCookie(cookie)
	h.ServeHTTP(httptest.NewRecorder(), req)
	return u, id, err
}

func TestPasswordChangeSignsOut(t *testing.T) {
	ctx := context.Background()
	s, _, _ := newTest(t)
	u := mustUser(t, s, "dave", false)
	keep, other := login(t, s, u), login(t, s, u)
	_, keepID, _ := whoami(s, keep)

	if err := s.ChangePassword(ctx, u.ID, "wrong", "a new password", keepID); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong current err = %v", err)
	}
	if err := s.ChangePassword(ctx, u.ID, "correct horse dave", "a new password", keepID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := whoami(s, keep); err != nil {
		t.Errorf("kept session gone: %v", err)
	}
	if _, _, err := whoami(s, other); !errors.Is(err, ErrNotFound) {
		t.Errorf("other session still valid: %v", err)
	}
	if _, err := s.Authenticate(ctx, "dave", "a new password"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPassword(ctx, u.ID, "yet another password", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := whoami(s, keep); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetPassword with no session kept left one valid: %v", err)
	}
}

func TestSessions(t *testing.T) {
	ctx := context.Background()
	s, db, c := newTest(t)
	c.t = time.Now() // SCS computes deadlines from the real clock
	u := mustUser(t, s, "erin", false)
	cookie := login(t, s, u)
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode || cookie.Path != "/" || cookie.MaxAge <= 0 {
		t.Errorf("cookie attributes: %+v", cookie)
	}

	var key string
	var data []byte
	var expiry, seen int64
	if err := db.R.QueryRow(`SELECT token_hash, data, expiry, last_seen_at FROM login_session`).
		Scan(&key, &data, &expiry, &seen); err != nil {
		t.Fatal(err)
	}
	if key == cookie.Value || key != storeKey(cookie.Value) {
		t.Fatal("session token is not stored hashed")
	}
	// The row expires after the idle timeout; the session data carries the absolute deadline.
	if d := time.Until(time.Unix(expiry, 0)); d < SessionIdleTimeout-time.Minute || d > SessionIdleTimeout {
		t.Errorf("expiry in %v", d)
	}
	deadline, _, err := sessionCodec{}.Decode(data)
	if d := time.Until(deadline); err != nil || d < SessionMaxAge-time.Minute || d > SessionMaxAge {
		t.Errorf("deadline in %v (%v)", d, err)
	}

	got, id, err := whoami(s, cookie)
	if err != nil || got.ID != u.ID || id != key[:sessionIDLen] {
		t.Fatalf("whoami = %+v %q %v", got, id, err)
	}
	if _, _, err := whoami(s, &http.Cookie{Name: SessionCookie, Value: cookie.Value + "x"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown token err = %v", err)
	}

	// Ordinary requests within the hour do not rewrite the row.
	c.add(10 * time.Minute)
	_, _, _ = whoami(s, cookie)
	var seen2 int64
	_ = db.R.QueryRow(`SELECT last_seen_at FROM login_session`).Scan(&seen2)
	if seen2 != seen {
		t.Errorf("row rewritten within the hour")
	}

	list, err := s.Sessions(ctx, u.ID)
	if err != nil || len(list) != 1 || list[0].UserAgent != "test-agent" || list[0].IP != "192.0.2.1" || list[0].ID != id {
		t.Fatalf("Sessions = %+v, %v", list, err)
	}

	// Idle sessions expire.
	c.add(SessionIdleTimeout)
	if _, _, err := whoami(s, cookie); !errors.Is(err, ErrNotFound) {
		t.Fatalf("idle session err = %v", err)
	}
	if list, _ := s.Sessions(ctx, u.ID); len(list) != 0 {
		t.Fatalf("expired session listed: %+v", list)
	}
	if n, err := s.DeleteExpiredSessions(ctx); err != nil || n != 1 {
		t.Fatalf("DeleteExpiredSessions = %d, %v", n, err)
	}

	// Logout and deleting by ID.
	c.t = time.Now()
	c1, c2 := login(t, s, u), login(t, s, u)
	_, id1, _ := whoami(s, c1)
	if err := s.DeleteSessionByID(ctx, u.ID+1, id1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete another user's session err = %v", err)
	}
	if err := s.DeleteSessionByID(ctx, u.ID, "'; DROP TABLE x--"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bad id err = %v", err)
	}
	if err := s.DeleteSessionByID(ctx, u.ID, id1); err != nil {
		t.Fatal(err)
	}
	if _, _, err := whoami(s, c1); !errors.Is(err, ErrNotFound) {
		t.Fatal("deleted session still valid")
	}
	h := s.LoadAndSave(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := s.Logout(r.Context()); err != nil {
			t.Error(err)
		}
	}), nil)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	req.AddCookie(c2)
	h.ServeHTTP(httptest.NewRecorder(), req)
	if _, _, err := whoami(s, c2); !errors.Is(err, ErrNotFound) {
		t.Fatal("logged-out session still valid")
	}
}

// A token planted in the browser before login is replaced, not promoted.
func TestLoginRenewsToken(t *testing.T) {
	s, _, _ := newTest(t)
	u := mustUser(t, s, "frida", false)
	planted := login(t, s, u)
	h := s.LoadAndSave(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = s.Login(r.Context(), u, "", "")
	}), nil)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	req.AddCookie(planted)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var fresh string
	for _, c := range rec.Result().Cookies() {
		if c.Name == SessionCookie {
			fresh = c.Value
		}
	}
	if fresh == "" || fresh == planted.Value {
		t.Fatalf("token not renewed: %q", fresh)
	}
	if _, _, err := whoami(s, planted); !errors.Is(err, ErrNotFound) {
		t.Fatal("old token still valid after login")
	}
}

func TestTokens(t *testing.T) {
	ctx := context.Background()
	s, _, c := newTest(t)
	u := mustUser(t, s, "frank", false)
	other := mustUser(t, s, "grace", false)
	secret, tok, err := s.CreateToken(ctx, u.ID, "  backup script ")
	if err != nil {
		t.Fatal(err)
	}
	if !IsToken(secret) || len(secret) != len(TokenPrefix)+43 || tok.Name != "backup script" {
		t.Fatalf("token = %q, %+v", secret, tok)
	}
	if _, _, err := s.CreateToken(ctx, u.ID, " "); err == nil {
		t.Fatal("empty name accepted")
	}

	got, gt, err := s.TokenUser(ctx, secret)
	if err != nil || got.ID != u.ID || gt.LastUsedAt == nil {
		t.Fatalf("TokenUser = %+v %+v %v", got, gt, err)
	}
	c.add(time.Minute)
	if _, gt, _ = s.TokenUser(ctx, secret); !gt.LastUsedAt.Equal(c.now().Add(-time.Minute)) {
		t.Errorf("last used moved within the hour: %v", gt.LastUsedAt)
	}

	if err := s.DeleteToken(ctx, other.ID, tok.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete someone else's token err = %v", err)
	}
	list, _ := s.Tokens(ctx, u.ID)
	if len(list) != 1 || list[0].ID != tok.ID {
		t.Fatalf("Tokens = %+v", list)
	}
	if err := s.DeleteToken(ctx, u.ID, tok.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.TokenUser(ctx, secret); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoked token err = %v", err)
	}
}

func TestAppPasswords(t *testing.T) {
	ctx := context.Background()
	s, db, _ := newTest(t)
	u := mustUser(t, s, "heidi", false)
	if _, _, err := s.CreateAppPassword(ctx, u.ID, "Substreamer"); !errors.Is(err, ErrNoKey) {
		t.Fatalf("without key err = %v", err)
	}
	dir := t.TempDir()
	keyPath := filepath.Join(dir, KeyFile)
	if created, err := s.LoadKey(ctx, keyPath); err != nil || !created {
		t.Fatalf("LoadKey = %v, %v", created, err)
	}
	if fi, err := os.Stat(keyPath); err != nil || fi.Mode().Perm() != 0o600 || fi.Size() != 32 {
		t.Fatalf("key file: %v %v", fi, err)
	}

	p1, a1, err := s.CreateAppPassword(ctx, u.ID, "Substreamer")
	if err != nil {
		t.Fatal(err)
	}
	p2, _, _ := s.CreateAppPassword(ctx, u.ID, "Symfonium")
	if len(p1) != AppPasswordLen || p1 == p2 || strings.ContainsAny(p1, "0O1lI") {
		t.Fatalf("app passwords %q %q", p1, p2)
	}
	var sealed []byte
	_ = db.R.QueryRow(`SELECT secret FROM app_password WHERE id = ?`, a1.ID).Scan(&sealed)
	if strings.Contains(string(sealed), p1) {
		t.Fatal("app password stored in plain text")
	}

	// Re-opening with the same key decrypts both.
	s2 := New(db, WithParams(cheap))
	if created, err := s2.LoadKey(ctx, keyPath); err != nil || created {
		t.Fatalf("reload = %v, %v", created, err)
	}
	got, secrets, err := s2.AppPasswordSecrets(ctx, "HEIDI")
	if err != nil || got.ID != u.ID || len(secrets) != 2 || secrets[0].Secret != p1 || secrets[1].Secret != p2 {
		t.Fatalf("AppPasswordSecrets = %+v, %v", secrets, err)
	}

	// A ciphertext moved to another row does not decrypt.
	if _, err := db.W.Exec(`UPDATE app_password SET secret = (SELECT secret FROM app_password WHERE id = ?) WHERE id != ?`,
		a1.ID, a1.ID); err != nil {
		t.Fatal(err)
	}
	if _, secrets, _ = s2.AppPasswordSecrets(ctx, "heidi"); len(secrets) != 1 || secrets[0].ID != a1.ID {
		t.Fatalf("moved ciphertext decrypted: %+v", secrets)
	}

	// A different key decrypts nothing.
	s3 := New(db, WithParams(cheap))
	if _, err := s3.LoadKey(ctx, filepath.Join(dir, "other.key")); err != nil {
		t.Fatal(err)
	}
	if _, secrets, _ = s3.AppPasswordSecrets(ctx, "heidi"); len(secrets) != 0 {
		t.Fatalf("wrong key decrypted %d", len(secrets))
	}

	if err := s.TouchAppPassword(ctx, a1.ID); err != nil {
		t.Fatal(err)
	}
	list, _ := s.AppPasswords(ctx, u.ID)
	if len(list) != 2 || list[1].LastUsedAt == nil {
		t.Fatalf("AppPasswords = %+v", list)
	}
	if err := s.DeleteAppPassword(ctx, u.ID, a1.ID); err != nil {
		t.Fatal(err)
	}

	// A key file of the wrong size is refused.
	bad := filepath.Join(dir, "bad.key")
	_ = os.WriteFile(bad, []byte("short"), 0o600)
	if _, err := s3.LoadKey(ctx, bad); err == nil {
		t.Fatal("short key accepted")
	}
}

func TestDeleteUserCascades(t *testing.T) {
	ctx := context.Background()
	s, db, _ := newTest(t)
	mustUser(t, s, "admin", true)
	u := mustUser(t, s, "ivan", false)
	_, _ = s.LoadKey(ctx, filepath.Join(t.TempDir(), KeyFile))
	login(t, s, u)
	_, _, _ = s.CreateToken(ctx, u.ID, "t")
	_, _, _ = s.CreateAppPassword(ctx, u.ID, "a")
	if err := s.DeleteUser(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"login_session", "api_token", "app_password"} {
		var n int
		_ = db.R.QueryRow(`SELECT count(*) FROM ` + table).Scan(&n)
		if n != 0 {
			t.Errorf("%s has %d rows left", table, n)
		}
	}
}

func TestRandomString(t *testing.T) {
	seen := map[byte]int{}
	for range 200 {
		for _, b := range []byte(randomString(20, "ab")) {
			seen[b]++
		}
	}
	if len(seen) != 2 || seen['a'] < 1500 || seen['b'] < 1500 {
		t.Fatalf("distribution %v", seen)
	}
}

// Gob writes maps in random order; the codec must not, or every request rewrites the row.
func TestSessionCodecDeterministic(t *testing.T) {
	deadline := time.Unix(1_800_000_000, 0).UTC()
	values := map[string]any{keyUserID: int64(7), keyUserAgent: "ua", keyIP: "192.0.2.1", "a": "x", "z": true}
	first, err := sessionCodec{}.Encode(deadline, values)
	if err != nil {
		t.Fatal(err)
	}
	for range 200 {
		b, _ := sessionCodec{}.Encode(deadline, values)
		if !bytes.Equal(b, first) {
			t.Fatal("same session encoded to different bytes")
		}
	}
	d, got, err := sessionCodec{}.Decode(first)
	if err != nil || !d.Equal(deadline) || got[keyUserID] != int64(7) || got["z"] != true || len(got) != len(values) {
		t.Fatalf("round trip = %v %v %v", d, got, err)
	}
}

func TestSecureCookiePerRequest(t *testing.T) {
	s, _, _ := newTest(t)
	u := mustUser(t, s, "secure", false)
	h := s.LoadAndSave(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = s.Login(r.Context(), u, "", "")
		w.WriteHeader(http.StatusNoContent) // the cookie must be set before the header goes out
	}), func(r *http.Request) bool { return r.Header.Get("X-Forwarded-Proto") == "https" })
	for _, https := range []bool{false, true} {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
		if https {
			req.Header.Set("X-Forwarded-Proto", "https")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		cs := rec.Result().Cookies()
		if len(cs) != 1 || cs[0].Secure != https || !cs[0].HttpOnly || cs[0].SameSite != http.SameSiteLaxMode {
			t.Errorf("https=%v: cookies %+v", https, cs)
		}
	}
}

func TestSessionStoreRequiresUser(t *testing.T) {
	s, _, _ := newTest(t)
	h := s.LoadAndSave(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.sessions.Put(r.Context(), "x", "y") // no user: must not be stored
	}), nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if len(rec.Result().Cookies()) != 0 {
		t.Fatal("a session without a user was saved")
	}
}

func TestUsernameCaseFolding(t *testing.T) {
	ctx := context.Background()
	s, _, _ := newTest(t)
	u := mustUser(t, s, "Zoé", false)
	if _, err := s.CreateUser(ctx, "ZOÉ", "another password", false); !errors.Is(err, ErrUsernameTaken) {
		t.Fatalf("non-ASCII case duplicate err = %v", err)
	}
	if _, err := s.CreateUser(ctx, "Zoé", "another password", false); !errors.Is(err, ErrUsernameTaken) {
		t.Fatalf("decomposed duplicate err = %v", err)
	}
	if got, err := s.UserByName(ctx, "zoé"); err != nil || got.ID != u.ID || got.Username != "Zoé" {
		t.Fatalf("UserByName = %+v, %v", got, err)
	}
	if _, err := s.Authenticate(ctx, "ZOÉ", "correct horse Zoé"); err != nil {
		t.Fatalf("Authenticate with other case: %v", err)
	}
	other := mustUser(t, s, "Straße", false)
	if _, err := s.UpdateUser(ctx, other.ID, UserUpdate{Username: ptr("zoÉ")}, ""); !errors.Is(err, ErrUsernameTaken) {
		t.Fatalf("rename onto a folded duplicate err = %v", err)
	}
}

func TestNameLimits(t *testing.T) {
	s, _, _ := newTest(t)
	u := mustUser(t, s, "names", false)
	ctx := context.Background()
	if _, _, err := s.CreateToken(ctx, u.ID, strings.Repeat("é", MaxNameLen)); err != nil {
		t.Fatalf("100-character name refused: %v", err)
	}
	var pe *PolicyError
	if _, _, err := s.CreateToken(ctx, u.ID, strings.Repeat("é", MaxNameLen+1)); !errors.As(err, &pe) {
		t.Fatalf("101-character name err = %v", err)
	}
}

// gen_common_passwords.go cannot import this package, so check its copy of the constant.
func TestGeneratorMinLenInSync(t *testing.T) {
	src, err := os.ReadFile("gen_common_passwords.go")
	if err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf("const minLen = %d ", MinPasswordLen); !strings.Contains(string(src), want) {
		t.Fatalf("gen_common_passwords.go does not contain %q", want)
	}
}

func TestLoadKeyConcurrent(t *testing.T) {
	ctx := context.Background()
	_, db, _ := newTest(t)
	path := filepath.Join(t.TempDir(), KeyFile)
	var created atomic.Int32
	var wg sync.WaitGroup
	svcs := make([]*Service, 8)
	for i := range svcs {
		svcs[i] = New(db, WithParams(cheap))
		wg.Go(func() {
			c, err := svcs[i].LoadKey(ctx, path)
			if err != nil {
				t.Error(err)
			}
			if c {
				created.Add(1)
			}
		})
	}
	wg.Wait()
	if created.Load() != 1 {
		t.Fatalf("%d processes created the key", created.Load())
	}
	// All of them use the same key: what one encrypts, another decrypts.
	u := mustUser(t, svcs[0], "kim", false)
	p, _, err := svcs[0].CreateAppPassword(ctx, u.ID, "app")
	if err != nil {
		t.Fatal(err)
	}
	if _, secrets, _ := svcs[7].AppPasswordSecrets(ctx, "kim"); len(secrets) != 1 || secrets[0].Secret != p {
		t.Fatalf("keys differ: %+v", secrets)
	}
	if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 1 {
		t.Fatalf("temporary files left: %v", entries)
	}
}

func TestAppPasswordKeyLossIsLogged(t *testing.T) {
	ctx := context.Background()
	var logs bytes.Buffer
	_, db, _ := newTest(t)
	s := New(db, WithParams(cheap), WithLogger(zerolog.New(&logs)))
	u := mustUser(t, s, "lou", false)
	dir := t.TempDir()
	if _, err := s.LoadKey(ctx, filepath.Join(dir, "a.key")); err != nil {
		t.Fatal(err)
	}
	_, _, _ = s.CreateAppPassword(ctx, u.ID, "app")
	// Starting with a new key while app passwords exist is a warning at startup...
	s2 := New(db, WithParams(cheap), WithLogger(zerolog.New(&logs)))
	if _, err := s2.LoadKey(ctx, filepath.Join(dir, "b.key")); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logs.String(), "existing app passwords no longer work") {
		t.Errorf("no startup warning: %s", logs.String())
	}
	// ...and each login attempt that meets an undecryptable one says so too.
	logs.Reset()
	_, _, _ = s2.AppPasswordSecrets(ctx, "lou")
	if !strings.Contains(logs.String(), "does not decrypt") {
		t.Errorf("no decrypt warning: %s", logs.String())
	}
}

// Flushing, io.Copy and hijacking go through the middleware's writer, and each saves the
// session before the header can go out.
func TestSessionWriterInterfaces(t *testing.T) {
	s, db, _ := newTest(t)
	u := mustUser(t, s, "flusher", false)
	cases := map[string]func(w http.ResponseWriter){
		"Flusher": func(w http.ResponseWriter) {
			f, ok := w.(http.Flusher)
			if !ok {
				t.Fatal("no http.Flusher")
			}
			f.Flush()
		},
		"ResponseController": func(w http.ResponseWriter) {
			if err := http.NewResponseController(w).Flush(); err != nil {
				t.Fatal(err)
			}
		},
		"ReaderFrom": func(w http.ResponseWriter) {
			if _, err := io.Copy(w, strings.NewReader("body")); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, use := range cases {
		h := s.LoadAndSave(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = s.Login(r.Context(), u, "", "")
			use(w)
		}), nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		if len(rec.Result().Cookies()) != 1 {
			t.Errorf("%s: header went out without the session cookie", name)
		}
		if name != "ReaderFrom" && !rec.Flushed {
			t.Errorf("%s: not flushed", name)
		}
	}

	// A hijacking handler (as a WebSocket upgrade) still gets its session stored.
	before := countRows(t, db, "login_session")
	srv := httptest.NewServer(s.LoadAndSave(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = s.Login(r.Context(), u, "", "")
		conn, buf, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		_, _ = buf.WriteString("HTTP/1.1 204 No Content\r\nConnection: close\r\n\r\n")
		_ = buf.Flush()
		_ = conn.Close()
	}), nil))
	defer srv.Close()
	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if countRows(t, db, "login_session") != before+1 {
		t.Error("hijacked request's session not stored")
	}
}

func countRows(t *testing.T, db *store.DB, table string) int {
	t.Helper()
	var n int
	if err := db.R.QueryRow(`SELECT count(*) FROM ` + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// A session row in an encoding this musicd cannot read logs the user out instead of failing.
func TestUndecodableSessionRow(t *testing.T) {
	s, db, _ := newTest(t)
	u := mustUser(t, s, "olddata", false)
	cookie := login(t, s, u)
	if _, err := db.W.Exec(`UPDATE login_session SET data = x'00ff'`); err != nil {
		t.Fatal(err)
	}
	h := s.LoadAndSave(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := s.SessionUser(r.Context()); !errors.Is(err, ErrNotFound) {
			t.Errorf("SessionUser err = %v", err)
		}
	}), nil)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if countRows(t, db, "login_session") != 0 {
		t.Error("undecodable row not removed")
	}
}

// Without hard links (FAT, exFAT, some network mounts), the key is created in place instead.
func TestLoadKeyWithoutHardLinks(t *testing.T) {
	ctx := context.Background()
	defer func(f func(string, string) error) { linkFile = f }(linkFile)
	linkFile = func(oldname, newname string) error {
		return &os.LinkError{Op: "link", Old: oldname, New: newname, Err: syscall.ENOTSUP}
	}
	_, db, _ := newTest(t)
	dir := t.TempDir()
	path := filepath.Join(dir, KeyFile)
	var created atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			c, err := New(db, WithParams(cheap)).LoadKey(ctx, path)
			if err != nil {
				t.Error(err)
			}
			if c {
				created.Add(1)
			}
		})
	}
	wg.Wait()
	if created.Load() != 1 {
		t.Fatalf("%d processes created the key", created.Load())
	}
	if fi, err := os.Stat(path); err != nil || fi.Size() != 32 || fi.Mode().Perm() != 0o600 {
		t.Fatalf("key file: %v %v", fi, err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Fatalf("temporary files left: %v", entries)
	}
}

func TestUndecryptableWarnedOnce(t *testing.T) {
	ctx := context.Background()
	var logs bytes.Buffer
	_, db, _ := newTest(t)
	s := New(db, WithParams(cheap))
	u := mustUser(t, s, "quiet", false)
	dir := t.TempDir()
	_, _ = s.LoadKey(ctx, filepath.Join(dir, "a.key"))
	_, _, _ = s.CreateAppPassword(ctx, u.ID, "app")
	s2 := New(db, WithParams(cheap), WithLogger(zerolog.New(&logs)))
	_, _ = s2.LoadKey(ctx, filepath.Join(dir, "b.key"))
	logs.Reset()
	for range 5 {
		_, _, _ = s2.AppPasswordSecrets(ctx, "quiet")
	}
	if n := strings.Count(logs.String(), "does not decrypt"); n != 1 {
		t.Errorf("warned %d times", n)
	}
	if strings.Contains(logs.String(), "quiet") {
		t.Errorf("username in the log: %s", logs.String())
	}
}

// The middleware's writer has an optional interface only when the writer underneath does.
func TestSessionWriterHonestInterfaces(t *testing.T) {
	s, _, _ := newTest(t)
	var hijacker, flusher bool
	h := s.LoadAndSave(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, hijacker = w.(http.Hijacker)
		_, flusher = w.(http.Flusher)
	}), nil)
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil)) // a recorder cannot hijack
	if hijacker || !flusher {
		t.Fatalf("recorder: hijacker=%v flusher=%v, want false, true", hijacker, flusher)
	}
	srv := httptest.NewServer(h) // HTTP/1.1 can
	defer srv.Close()
	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if !hijacker || !flusher {
		t.Fatalf("HTTP/1.1: hijacker=%v flusher=%v, want true, true", hijacker, flusher)
	}
}

// Only "hard links are not supported" errors fall back to creating the key in place.
func TestLoadKeyLinkFailure(t *testing.T) {
	ctx := context.Background()
	defer func(f func(string, string) error) { linkFile = f }(linkFile)
	linkFile = func(oldname, newname string) error {
		return &os.LinkError{Op: "link", Old: oldname, New: newname, Err: syscall.ENOSPC}
	}
	_, db, _ := newTest(t)
	dir := t.TempDir()
	_, err := New(db, WithParams(cheap)).LoadKey(ctx, filepath.Join(dir, KeyFile))
	if !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("err = %v, want the link error", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("files left: %v", entries)
	}
	for _, e := range []error{syscall.ENOTSUP, syscall.EOPNOTSUPP, syscall.ENOSYS, syscall.EPERM} {
		if !linksUnsupported(&os.LinkError{Err: e}) {
			t.Errorf("%v not treated as unsupported", e)
		}
	}
	for _, e := range []error{syscall.ENOSPC, syscall.EACCES, syscall.ENOENT} {
		if linksUnsupported(&os.LinkError{Err: e}) {
			t.Errorf("%v treated as unsupported", e)
		}
	}
}

// If the process that created the key file fails and removes it, the waiting one creates it.
func TestLoadKeyCreatorGivesUp(t *testing.T) {
	ctx := context.Background()
	_, db, _ := newTest(t)
	path := filepath.Join(t.TempDir(), KeyFile)
	if err := os.WriteFile(path, nil, 0o600); err != nil { // half-written by another process
		t.Fatal(err)
	}
	go func() {
		time.Sleep(120 * time.Millisecond)
		_ = os.Remove(path) // ...which then fails and cleans up
	}()
	created, err := New(db, WithParams(cheap)).LoadKey(ctx, path)
	if err != nil || !created {
		t.Fatalf("LoadKey = %v, %v", created, err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Size() != 32 {
		t.Fatalf("key file: %v %v", fi, err)
	}
}

// UpdateUser changes every field or none.
func TestUpdateUserAtomic(t *testing.T) {
	ctx := context.Background()
	s, _, _ := newTest(t)
	admin := mustUser(t, s, "admin", true)
	mustUser(t, s, "ann", false)
	bob := mustUser(t, s, "bob", false)
	sp := func(v string) *string { return &v }
	bp := func(v bool) *bool { return &v }

	// The rename collides, so the new password must not be applied either.
	if _, err := s.UpdateUser(ctx, bob.ID, UserUpdate{Username: sp("ANN"), Password: sp("a different password")}, ""); !errors.Is(err, ErrUsernameTaken) {
		t.Fatalf("err = %v", err)
	}
	if _, err := s.Authenticate(ctx, "bob", "correct horse bob"); err != nil {
		t.Fatalf("password changed although the update failed: %v", err)
	}
	// Demoting the last admin fails after the rename in the same update: no rename either.
	if _, err := s.UpdateUser(ctx, admin.ID, UserUpdate{Username: sp("root"), Admin: bp(false)}, ""); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("err = %v", err)
	}
	if u, _ := s.User(ctx, admin.ID); u.Username != "admin" || !u.IsAdmin {
		t.Fatalf("partly applied: %+v", u)
	}
	u, err := s.UpdateUser(ctx, bob.ID, UserUpdate{Username: sp("robert"), Password: sp("a different password"), Admin: bp(true)}, "")
	if err != nil || u.Username != "robert" || !u.IsAdmin {
		t.Fatalf("UpdateUser = %+v, %v", u, err)
	}
	if _, err := s.Authenticate(ctx, "robert", "a different password"); err != nil {
		t.Fatal(err)
	}
}

func ptr[T any](v T) *T { return &v }
