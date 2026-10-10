package library

import (
	"context"
	"path/filepath"
	"testing"
)

func TestAlbumFolders(t *testing.T) {
	ctx := context.Background()
	lib, db := newTestLibrary(t, 3)
	exec := func(q string) {
		t.Helper()
		if _, err := db.W.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	folders := func() []AlbumFolder {
		t.Helper()
		a, err := lib.Album(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		if a.FileCount != 3 || a.SizeBytes != 300 {
			t.Errorf("files %d, size %d", a.FileCount, a.SizeBytes)
		}
		return a.Folders
	}
	want := AlbumFolder{RootID: 1, RootName: "Music", Dir: "Album", Path: filepath.Join("/music", "Album")}
	if f := folders(); len(f) != 1 || f[0] != want {
		t.Errorf("one folder: %+v", f)
	}
	// Disc folders count as the album folder.
	exec(`UPDATE track SET rel_dir = 'Album/CD1' WHERE id = 1`)
	exec(`UPDATE track SET rel_dir = 'Album/Disc 2' WHERE id = 2`)
	if f := folders(); len(f) != 1 || f[0] != want {
		t.Errorf("disc folders: %+v", f)
	}
	exec(`UPDATE track SET rel_dir = 'Elsewhere' WHERE id = 3`)
	if f := folders(); len(f) != 2 || f[1].Dir != "Elsewhere" {
		t.Errorf("two folders: %+v", f)
	}
	// Disc folders right in the music folder belong to the music folder itself.
	exec(`UPDATE track SET rel_dir = 'CD1'`)
	if f := folders(); len(f) != 1 || f[0].Dir != "" || f[0].Path != "/music" {
		t.Errorf("top-level disc folder: %+v", f)
	}
}
