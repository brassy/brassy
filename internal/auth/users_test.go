package auth

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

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
	if _, err := s.UpdateUser(ctx, admin.ID, UserUpdate{Admin: ptr(false)}, 0); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("demote last admin err = %v", err)
	}
	if err := s.DeleteUser(ctx, admin.ID); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("delete last admin err = %v", err)
	}
	if _, err := s.UpdateUser(ctx, bob.ID, UserUpdate{Admin: ptr(true)}, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteUser(ctx, admin.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteUser(ctx, admin.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete again err = %v", err)
	}

	if _, err := s.UpdateUser(ctx, bob.ID, UserUpdate{Username: ptr("robert")}, 0); err != nil {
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
	if err := s.SetPassword(ctx, u.ID, "yet another password", 0); err != nil {
		t.Fatal(err)
	}
	if _, _, err := whoami(s, keep); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetPassword with no session kept left one valid: %v", err)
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
	if _, err := s.UpdateUser(ctx, other.ID, UserUpdate{Username: ptr("zoÉ")}, 0); !errors.Is(err, ErrUsernameTaken) {
		t.Fatalf("rename onto a folded duplicate err = %v", err)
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
	if _, err := s.UpdateUser(
		ctx,
		bob.ID,
		UserUpdate{Username: sp("ANN"), Password: sp("a different password")},
		0,
	); !errors.Is(
		err,
		ErrUsernameTaken,
	) {
		t.Fatalf("err = %v", err)
	}
	if _, err := s.Authenticate(ctx, "bob", "correct horse bob"); err != nil {
		t.Fatalf("password changed although the update failed: %v", err)
	}
	// Demoting the last admin fails after the rename in the same update: no rename either.
	if _, err := s.UpdateUser(
		ctx,
		admin.ID,
		UserUpdate{Username: sp("root"), Admin: bp(false)},
		0,
	); !errors.Is(
		err,
		ErrLastAdmin,
	) {
		t.Fatalf("err = %v", err)
	}
	if u, _ := s.User(ctx, admin.ID); u.Username != "admin" || !u.IsAdmin {
		t.Fatalf("partly applied: %+v", u)
	}
	u, err := s.UpdateUser(
		ctx,
		bob.ID,
		UserUpdate{Username: sp("robert"), Password: sp("a different password"), Admin: bp(true)},
		0,
	)
	if err != nil || u.Username != "robert" || !u.IsAdmin {
		t.Fatalf("UpdateUser = %+v, %v", u, err)
	}
	if _, err := s.Authenticate(ctx, "robert", "a different password"); err != nil {
		t.Fatal(err)
	}
}
