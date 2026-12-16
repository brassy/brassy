package library

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brassy/brassy/internal/store"
)

// newTestLibrary returns a library with tracks 1..n of 60 s each.
func newTestLibrary(t *testing.T, n int) (*Service, *store.DB) {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.W.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO library_root(id, path, name) VALUES (1, '/music', 'Music')`)
	exec(`INSERT INTO artwork(id, hash, source, mime) VALUES (7, 'h', 'folder', 'image/jpeg')`)
	exec(`INSERT INTO album(id, title, sort_title, album_artist, group_key, artwork_id, added_at, updated_at)
		VALUES (1, 'Album', 'Album', 'Artist', 'k', 7, 0, 0)`)
	for i := 1; i <= n; i++ {
		exec(`INSERT INTO track(id, root_id, path, rel_dir, size, mtime, album_id, title, artist, track_no, duration_ms,
			codec, container, mime, lossless, added_at, updated_at)
			VALUES (?, 1, ?, 'Album', 100, 0, 1, ?, 'Artist', ?, 60000, 'flac', 'flac', 'audio/flac', 1, 0, 0)`,
			i, fmt.Sprintf("/music/Album/%02d.flac", i), fmt.Sprintf("Song %d", i), i)
	}
	return New(db), db
}

func trackIDs(p *Playlist) string {
	ids := make([]string, len(p.Tracks))
	for i, t := range p.Tracks {
		ids[i] = fmt.Sprint(t.ID)
	}
	return strings.Join(ids, " ")
}

func TestPlaylistLifecycle(t *testing.T) {
	lib, db := newTestLibrary(t, 5)
	ctx := context.Background()
	before, _ := store.SystemUpdateID(ctx, db.R)

	p, err := lib.CreatePlaylist(ctx, "  Road trip ", "", []int64{3, 1, 3})
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "Road trip" || trackIDs(p) != "3 1 3" || p.TrackCount != 3 || p.DurationMS != 180000 ||
		p.ReadOnly || p.Artwork == nil || p.Artwork.ID != 7 || p.Artwork.Version != "h" {
		t.Fatalf("created %+v (tracks %s)", p.PlaylistSummary, trackIDs(p))
	}

	steps := []struct {
		name string
		do   func() (*Playlist, error)
		want string
	}{
		{
			"insert at 1",
			func() (*Playlist, error) { return lib.AddPlaylistTracks(ctx, p.ID, []int64{5, 4}, 1) },
			"3 5 4 1 3",
		},
		{
			"append",
			func() (*Playlist, error) { return lib.AddPlaylistTracks(ctx, p.ID, []int64{2}, -1) },
			"3 5 4 1 3 2",
		},
		{
			"move first to last",
			func() (*Playlist, error) { return lib.MovePlaylistItem(ctx, p.ID, 0, 5) },
			"5 4 1 3 2 3",
		},
		{
			"move last to second",
			func() (*Playlist, error) { return lib.MovePlaylistItem(ctx, p.ID, 5, 1) },
			"5 3 4 1 3 2",
		},
		{
			"remove duplicates by position",
			func() (*Playlist, error) { return lib.RemovePlaylistItems(ctx, p.ID, []int{1, 4}) },
			"5 4 1 2",
		},
	}
	for _, s := range steps {
		got, err := s.do()
		if err != nil {
			t.Fatalf("%s: %v", s.name, err)
		}
		if trackIDs(got) != s.want {
			t.Fatalf("%s: %s, want %s", s.name, trackIDs(got), s.want)
		}
	}

	name, comment := "Night drive", "for later"
	p, err = lib.UpdatePlaylist(ctx, p.ID, PlaylistPatch{Name: &name, Comment: &comment})
	if err != nil || p.Name != name || p.Comment != comment || trackIDs(p) != "5 4 1 2" {
		t.Fatalf("update: %+v, %v", p, err)
	}
	if after, _ := store.SystemUpdateID(ctx, db.R); after <= before {
		t.Error("playlist changes must bump the system update ID")
	}

	list, err := lib.Playlists(ctx)
	if err != nil || len(list) != 1 || list[0].TrackCount != 4 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	_, m3u, err := lib.PlaylistM3U8(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := "#EXTM3U\n#PLAYLIST:Night drive\n#EXTINF:60,Artist - Song 5\n/music/Album/05.flac\n"
	if !strings.HasPrefix(string(m3u), want) || strings.Count(string(m3u), "#EXTINF") != 4 {
		t.Errorf("m3u8 =\n%s", m3u)
	}

	if err := lib.DeletePlaylist(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := lib.Playlist(ctx, p.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("after delete: %v", err)
	}
}

func TestPlaylistErrors(t *testing.T) {
	lib, db := newTestLibrary(t, 2)
	ctx := context.Background()
	p, err := lib.CreatePlaylist(ctx, "Mine", "", []int64{1})
	if err != nil {
		t.Fatal(err)
	}
	empty := " "
	for name, err := range map[string]error{
		"empty name":       func() error { _, err := lib.CreatePlaylist(ctx, " ", "", nil); return err }(),
		"rename to empty":  func() error { _, err := lib.UpdatePlaylist(ctx, p.ID, PlaylistPatch{Name: &empty}); return err }(),
		"unknown track":    func() error { _, err := lib.AddPlaylistTracks(ctx, p.ID, []int64{99}, -1); return err }(),
		"nothing to add":   func() error { _, err := lib.AddPlaylistTracks(ctx, p.ID, nil, -1); return err }(),
		"bad position":     func() error { _, err := lib.RemovePlaylistItems(ctx, p.ID, []int{1}); return err }(),
		"bad move":         func() error { _, err := lib.MovePlaylistItem(ctx, p.ID, 0, 3); return err }(),
		"unknown playlist": func() error { _, err := lib.AddPlaylistTracks(ctx, 99, []int64{1}, -1); return err }(),
	} {
		want := ErrInvalid
		if name == "unknown playlist" {
			want = ErrNotFound
		}
		if !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", name, err, want)
		}
	}

	// Playlists imported from m3u files cannot be changed through the API.
	if _, err := db.W.Exec(`INSERT INTO playlist(id, name, source_path, created_at, updated_at)
		VALUES (50, 'Imported', '/music/list.m3u', 0, 0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := lib.AddPlaylistTracks(ctx, 50, []int64{1}, -1); !errors.Is(err, ErrReadOnly) {
		t.Errorf("add to imported: %v", err)
	}
	if err := lib.DeletePlaylist(ctx, 50); !errors.Is(err, ErrReadOnly) {
		t.Errorf("delete imported: %v", err)
	}
	if got, err := lib.Playlist(ctx, 50); err != nil || !got.ReadOnly {
		t.Errorf("imported playlist = %+v, %v", got, err)
	}
}

func TestPlaylistExportLeavesOutArchivedTracks(t *testing.T) {
	ctx := context.Background()
	lib, db := newTestLibrary(t, 1)
	dir := t.TempDir()
	archive := filepath.Join(dir, "Packed.zip")
	if err := os.WriteFile(archive, []byte("PK"), 0o644); err != nil {
		t.Fatal(err)
	}
	for i, p := range []string{filepath.Join(archive, "01.flac"), filepath.Join(archive, "02.flac")} {
		if _, err := db.W.Exec(`INSERT INTO track(id, root_id, path, rel_dir, size, mtime, title, artist, duration_ms,
			codec, container, mime, lossless, added_at, updated_at)
			VALUES (?, 1, ?, 'Packed.zip', 100, 0, 'Zipped', 'Artist', 60000, 'flac', 'flac', 'audio/flac', 1, 0, 0)`,
			10+i, p); err != nil {
			t.Fatal(err)
		}
	}
	p, err := lib.CreatePlaylist(ctx, "Mixed", "", []int64{10, 1, 11})
	if err != nil {
		t.Fatal(err)
	}
	_, m3u, err := lib.PlaylistM3U8(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := "#EXTM3U\n#PLAYLIST:Mixed\n# 2 tracks are stored in zip archives and were left out.\n" +
		"#EXTINF:60,Artist - Song 1\n/music/Album/01.flac\n"
	if string(m3u) != want {
		t.Errorf("m3u8 =\n%s", m3u)
	}
}

func TestAlbumInArchive(t *testing.T) {
	ctx := context.Background()
	lib, db := newTestLibrary(t, 1)
	if a, err := lib.Album(ctx, 1); err != nil || a.InArchive {
		t.Fatalf("plain album: %+v %v", a, err)
	}
	if _, err := db.W.Exec(`UPDATE track SET rel_dir = 'Bandcamp/Album.zip'`); err != nil {
		t.Fatal(err)
	}
	if a, err := lib.Album(ctx, 1); err != nil || !a.InArchive {
		t.Errorf("album in an archive: %+v %v", a, err)
	}
	page, err := lib.Albums(ctx, AlbumFilter{})
	if err != nil || len(page.Items) != 1 || !page.Items[0].InArchive {
		t.Errorf("album list: %+v %v", page.Items, err)
	}
}

// hideTracks moves tracks into a switched-off music folder.
func hideTracks(t *testing.T, db *store.DB, ids ...int64) {
	t.Helper()
	if _, err := db.W.Exec(
		`INSERT OR IGNORE INTO library_root(id, path, name, enabled) VALUES (2, '/off', 'Off', 0)`,
	); err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		if _, err := db.W.Exec(`UPDATE track SET root_id = 2 WHERE id = ?`, id); err != nil {
			t.Fatal(err)
		}
	}
}

// storedItems returns every entry of a playlist, hidden ones included.
func storedItems(t *testing.T, db *store.DB, id int64) string {
	t.Helper()
	rows, err := db.R.Query(`SELECT track_id FROM playlist_item WHERE playlist_id = ? ORDER BY position`, id)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var tr int64
		if err := rows.Scan(&tr); err != nil {
			t.Fatal(err)
		}
		out = append(out, fmt.Sprint(tr))
	}
	return strings.Join(out, " ")
}

// Edits count positions over the visible entries only, and keep the entries of a
// switched-off folder after the visible entry that came before them.
func TestPlaylistEditsKeepHiddenEntries(t *testing.T) {
	ctx := context.Background()
	// A = 1, B = 2, C = 5 are visible; H1 = 3 and H2 = 4 are in a switched-off folder.
	cases := []struct {
		name          string
		stored        []int64
		edit          func(lib *Service, id int64) (*Playlist, error)
		list, stored2 string
	}{
		{
			"list",
			[]int64{1, 3, 2, 4},
			func(lib *Service, id int64) (*Playlist, error) { return lib.Playlist(ctx, id) },
			"1 2", "1 3 2 4",
		},
		{"remove B", []int64{1, 3, 2, 4}, func(lib *Service, id int64) (*Playlist, error) {
			return lib.RemovePlaylistItems(ctx, id, []int{1})
		}, "1", "1 3 4"},
		{"remove A", []int64{1, 3, 2, 4}, func(lib *Service, id int64) (*Playlist, error) {
			return lib.RemovePlaylistItems(ctx, id, []int{0})
		}, "2", "3 2 4"},
		{"remove after leading hidden", []int64{3, 1, 2}, func(lib *Service, id int64) (*Playlist, error) {
			return lib.RemovePlaylistItems(ctx, id, []int{0})
		}, "2", "3 2"},
		{"move A to the end", []int64{1, 3, 2, 4}, func(lib *Service, id int64) (*Playlist, error) {
			return lib.MovePlaylistItem(ctx, id, 0, 1)
		}, "2 1", "2 4 1 3"},
		{"insert at 1", []int64{1, 3, 2, 4}, func(lib *Service, id int64) (*Playlist, error) {
			return lib.AddPlaylistTracks(ctx, id, []int64{5}, 1)
		}, "1 5 2", "1 3 5 2 4"},
		{"insert first", []int64{3, 1}, func(lib *Service, id int64) (*Playlist, error) {
			return lib.AddPlaylistTracks(ctx, id, []int64{5}, 0)
		}, "5 1", "3 5 1"},
		{"append", []int64{1, 3, 2, 4}, func(lib *Service, id int64) (*Playlist, error) {
			return lib.AddPlaylistTracks(ctx, id, []int64{5}, -1)
		}, "1 2 5", "1 3 2 4 5"},
		{"replace", []int64{1, 3, 2, 4}, func(lib *Service, id int64) (*Playlist, error) {
			return lib.SetPlaylistTracks(ctx, id, []int64{5})
		}, "5", "5 3 4"},
		{"replace with nothing", []int64{1, 3, 2, 4}, func(lib *Service, id int64) (*Playlist, error) {
			return lib.SetPlaylistTracks(ctx, id, nil)
		}, "", "3 4"},
		{"rename", []int64{1, 3, 2, 4}, func(lib *Service, id int64) (*Playlist, error) {
			name := "Renamed"
			return lib.UpdatePlaylist(ctx, id, PlaylistPatch{Name: &name})
		}, "1 2", "1 3 2 4"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			lib, db := newTestLibrary(t, 5)
			p, err := lib.CreatePlaylist(ctx, "Mix", "", c.stored)
			if err != nil {
				t.Fatal(err)
			}
			hideTracks(t, db, 3, 4)
			got, err := c.edit(lib, p.ID)
			if err != nil {
				t.Fatal(err)
			}
			if trackIDs(got) != c.list || got.TrackCount != len(got.Tracks) {
				t.Errorf("listed %q (count %d), want %q", trackIDs(got), got.TrackCount, c.list)
			}
			if s := storedItems(t, db, p.ID); s != c.stored2 {
				t.Errorf("stored %q, want %q", s, c.stored2)
			}
		})
	}
}

func TestPlaylistRejectsHiddenTracksAndPositions(t *testing.T) {
	ctx := context.Background()
	lib, db := newTestLibrary(t, 3)
	p, err := lib.CreatePlaylist(ctx, "Mix", "", []int64{1, 3, 2})
	if err != nil {
		t.Fatal(err)
	}
	hideTracks(t, db, 3)
	for name, err := range map[string]error{
		"add hidden":     func() error { _, err := lib.AddPlaylistTracks(ctx, p.ID, []int64{3}, -1); return err }(),
		"replace hidden": func() error { _, err := lib.SetPlaylistTracks(ctx, p.ID, []int64{1, 3}); return err }(),
		"create hidden":  func() error { _, err := lib.CreatePlaylist(ctx, "New", "", []int64{3}); return err }(),
		"remove past visible": func() error {
			_, err := lib.RemovePlaylistItems(ctx, p.ID, []int{2})
			return err
		}(),
		"move past visible": func() error { _, err := lib.MovePlaylistItem(ctx, p.ID, 0, 2); return err }(),
	} {
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v, want %v", name, err, ErrInvalid)
		}
	}
	if s := storedItems(t, db, p.ID); s != "1 3 2" {
		t.Errorf("stored %q after refused edits", s)
	}
}

func TestPlaylistExportLeavesOutHiddenTracks(t *testing.T) {
	ctx := context.Background()
	lib, db := newTestLibrary(t, 2)
	p, err := lib.CreatePlaylist(ctx, "Mix", "", []int64{2, 1})
	if err != nil {
		t.Fatal(err)
	}
	hideTracks(t, db, 2)
	_, m3u, err := lib.PlaylistM3U8(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if want := "#EXTM3U\n#PLAYLIST:Mix\n#EXTINF:60,Artist - Song 1\n/music/Album/01.flac\n"; string(m3u) != want {
		t.Errorf("m3u8 =\n%s", m3u)
	}
}
