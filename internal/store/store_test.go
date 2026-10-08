package store

import (
	"context"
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
