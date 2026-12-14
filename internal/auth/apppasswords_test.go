package auth

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rs/zerolog"
)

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
	if _, err := db.W.Exec(
		`UPDATE app_password SET secret = (SELECT secret FROM app_password WHERE id = ?) WHERE id != ?`,
		a1.ID,
		a1.ID,
	); err != nil {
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

// createKey never replaces an existing key, even one written between LoadKey's read and create.
func TestCreateKeyExclusive(t *testing.T) {
	path := filepath.Join(t.TempDir(), KeyFile)
	first, err := createKey(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := createKey(path); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("second create err = %v, want fs.ErrExist", err)
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, first) {
		t.Fatal("the key was replaced")
	}
}
