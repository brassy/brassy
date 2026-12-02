package auth

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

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

func ptr[T any](v T) *T { return &v }
