package auth

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"
)

// login starts a session for u and returns its token.
func login(t *testing.T, s *Service, u User) string {
	t.Helper()
	token, _, err := s.Login(context.Background(), u, "test-agent", "192.0.2.1")
	if err != nil {
		t.Fatal(err)
	}
	return token
}

// whoami returns the user and session ID that token logs in.
func whoami(s *Service, token string) (User, int64, error) {
	u, sess, err := s.SessionUser(context.Background(), token)
	return u, sess.ID, err
}

func TestSessions(t *testing.T) {
	ctx := context.Background()
	s, db, c := newTest(t)
	u := mustUser(t, s, "erin", false)
	start := c.now()
	token := login(t, s, u)

	var hash []byte
	var seen, expires int64
	if err := db.R.QueryRow(`SELECT token_hash, last_seen_at, expires_at FROM login_session`).
		Scan(&hash, &seen, &expires); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(hash, hashToken(token)) {
		t.Fatal("session token is not stored hashed")
	}
	if expires != start.Add(SessionMaxAge).Unix() {
		t.Errorf("expires_at = %d, want created + SessionMaxAge", expires)
	}

	got, id, err := whoami(s, token)
	if err != nil || got.ID != u.ID || got.Username != "erin" || id == 0 {
		t.Fatalf("whoami = %+v %d %v", got, id, err)
	}
	if _, _, err := whoami(s, token+"x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown token err = %v", err)
	}

	// Ordinary requests within the hour do not write; after it, last_seen_at moves.
	c.add(10 * time.Minute)
	_, _, _ = whoami(s, token)
	var seen2 int64
	_ = db.R.QueryRow(`SELECT last_seen_at FROM login_session`).Scan(&seen2)
	if seen2 != seen {
		t.Errorf("row rewritten within the hour")
	}
	c.add(time.Hour)
	_, _, _ = whoami(s, token)
	_ = db.R.QueryRow(`SELECT last_seen_at FROM login_session`).Scan(&seen2)
	if seen2 != c.now().Unix() {
		t.Errorf("last_seen_at not updated after an hour")
	}

	list, err := s.Sessions(ctx, u.ID)
	if err != nil || len(list) != 1 || list[0].UserAgent != "test-agent" || list[0].IP != "192.0.2.1" ||
		list[0].ID != id ||
		!list[0].ExpiresAt.Equal(c.now().Add(SessionIdleTimeout)) {
		t.Fatalf("Sessions = %+v, %v", list, err)
	}

	// Idle sessions expire.
	c.add(SessionIdleTimeout)
	if _, _, err := whoami(s, token); !errors.Is(err, ErrNotFound) {
		t.Fatalf("idle session err = %v", err)
	}
	if list, _ := s.Sessions(ctx, u.ID); len(list) != 0 {
		t.Fatalf("expired session listed: %+v", list)
	}
	if n, err := s.DeleteExpiredSessions(ctx); err != nil || n != 1 {
		t.Fatalf("DeleteExpiredSessions = %d, %v", n, err)
	}

	// Sessions used every day still end SessionMaxAge after login.
	token = login(t, s, u)
	for range int(SessionMaxAge/(24*time.Hour)) - 1 {
		c.add(24 * time.Hour)
		if _, _, err := whoami(s, token); err != nil {
			t.Fatalf("session in daily use ended early: %v", err)
		}
	}
	c.add(48 * time.Hour)
	if _, _, err := whoami(s, token); !errors.Is(err, ErrNotFound) {
		t.Fatalf("session past SessionMaxAge err = %v", err)
	}

	// Logout and deleting by ID.
	t1, t2 := login(t, s, u), login(t, s, u)
	_, id1, _ := whoami(s, t1)
	if err := s.DeleteSession(ctx, u.ID+1, id1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete another user's session err = %v", err)
	}
	if err := s.DeleteSession(ctx, u.ID, id1); err != nil {
		t.Fatal(err)
	}
	if _, _, err := whoami(s, t1); !errors.Is(err, ErrNotFound) {
		t.Fatal("deleted session still valid")
	}
	if err := s.Logout(ctx, t2); err != nil {
		t.Fatal(err)
	}
	if _, _, err := whoami(s, t2); !errors.Is(err, ErrNotFound) {
		t.Fatal("logged-out session still valid")
	}
}
