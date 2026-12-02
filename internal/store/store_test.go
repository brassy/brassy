package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestOpenMigrate(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "musicd.db")
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	id, err := BumpSystemUpdateID(ctx, db.W)
	if err != nil || id != 1 {
		t.Fatalf("bump = %d, %v", id, err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	// Re-opening must not re-run migrations and must keep data.
	db, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	got, err := SystemUpdateID(ctx, db.R)
	if err != nil || got != 1 {
		t.Fatalf("system_update_id = %d, %v", got, err)
	}
	// FTS5 contentless_delete needs SQLite >= 3.43.
	if _, err := db.W.Exec(`INSERT INTO track_fts(rowid, title, artist, album) VALUES (1, 'a', 'b', 'c')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.W.Exec(`DELETE FROM track_fts WHERE rowid = 1`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.R.Exec(`INSERT INTO kv(key, value) VALUES ('x', 'y')`); err == nil {
		t.Error("reader pool should be read-only")
	}
}

func TestOpenTool(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "musicd.db")

	// A database that does not exist yet is created and migrated.
	db, err := OpenTool(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.W.Exec(`SELECT count(*) FROM user`); err != nil {
		t.Fatalf("not migrated: %v", err)
	}
	// A database from a newer musicd is refused rather than written to.
	if _, err := db.W.Exec(`INSERT INTO goose_db_version(version_id, is_applied) VALUES (9999, 1)`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	if _, err := OpenTool(ctx, path); !errors.Is(err, ErrSchemaMismatch) {
		t.Fatalf("newer schema err = %v", err)
	}

	// A database from an older musicd is refused too, not migrated.
	path2 := filepath.Join(t.TempDir(), "old.db")
	db, err = Open(ctx, path2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.W.Exec(`DELETE FROM goose_db_version WHERE version_id = (SELECT max(version_id) FROM goose_db_version)`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	if _, err := OpenTool(ctx, path2); !errors.Is(err, ErrSchemaMismatch) {
		t.Fatalf("older schema err = %v", err)
	}
}

// An empty file (from touch, or a failed first start) is a new database, not a mismatch.
func TestOpenToolEmptyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "musicd.db")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	db, err := OpenTool(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.W.Exec(`SELECT count(*) FROM user`); err != nil {
		t.Fatalf("not migrated: %v", err)
	}
}

// The visibility views (migration 00008) go down and come back up.
func TestVisibleViewsMigration(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "musicd.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	views := func() int {
		t.Helper()
		var n int
		if err := db.W.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'view' AND name LIKE 'visible_%'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := views(); n != 3 {
		t.Fatalf("views after up = %d", n)
	}
	p, err := provider(db.W)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(ctx, 7); err != nil {
		t.Fatal(err)
	}
	if n := views(); n != 0 {
		t.Errorf("views after down = %d", n)
	}
	if _, err := p.Up(ctx); err != nil {
		t.Fatal(err)
	}
	if n := views(); n != 3 {
		t.Errorf("views after up again = %d", n)
	}
}
