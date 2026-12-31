package scanner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/fsnotify/fsnotify"

	"github.com/brassy/brassy/internal/library"
	"github.com/brassy/brassy/internal/store"
)

func TestParsePlaylistFile(t *testing.T) {
	data := []byte("\xef\xbb\xbf#EXTM3U\n#PLAYLIST: Best of \n#EXTINF:123,Artist - Song\n02.flac\n\n" +
		"../Other/01.flac\nhttp://radio.example/stream\nfile:///music/Abs/03.flac\nSub\\04.flac\n")
	pl := parsePlaylistFile("/music/Album/list.m3u8", data)
	want := []string{"/music/Album/02.flac", "/music/Other/01.flac", "/music/Abs/03.flac", "/music/Album/Sub/04.flac"}
	if pl.name != "Best of" || strings.Join(pl.entries, "|") != strings.Join(want, "|") {
		t.Errorf("parsed %q %q", pl.name, pl.entries)
	}
	// No #PLAYLIST: the file name. Not UTF-8: Windows-1252.
	pl = parsePlaylistFile("/music/Café mix.m3u", []byte("Caf\xe9.flac\r\n"))
	if pl.name != "Café mix" || len(pl.entries) != 1 || pl.entries[0] != "/music/Café.flac" {
		t.Errorf("Windows-1252 file: %q %q", pl.name, pl.entries)
	}
}

func TestImportPlaylists(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	album := filepath.Join(e.dir, "Artist", "Album")
	lists := filepath.Join(e.dir, "Playlists")
	for _, n := range []string{"01", "02"} {
		makeTrack(
			t,
			filepath.Join(album, n+".flac"),
			map[string]string{"title": "Song " + n, "artist": "Artist", "album": "Album"},
		)
	}
	if err := os.MkdirAll(lists, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(path, body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// A ripper's album playlist only repeats the album, so it is skipped.
	write(filepath.Join(album, "playlist.m3u"), "01.flac\n02.flac\n")
	write(
		filepath.Join(lists, "best.m3u8"),
		"#EXTM3U\n#PLAYLIST:Best\n../Artist/Album/02.flac\nmissing.flac\n../Artist/Album/01.flac\n",
	)
	write(filepath.Join(e.dir, "mix.m3u"), "Artist\\Album\\01.flac\r\n")
	// An album playlist imported by an earlier version is removed.
	if _, err := e.db.W.Exec(
		`INSERT INTO playlist(name, source_path, created_at, updated_at) VALUES ('playlist', ?, 0, 0)`,
		normPath(filepath.Join(album, "playlist.m3u")),
	); err != nil {
		t.Fatal(err)
	}
	if err := e.sc.ScanAll(ctx, false); err != nil {
		t.Fatal(err)
	}
	lib := library.New(e.db)
	titles := func() map[string]string {
		t.Helper()
		ps, err := lib.Playlists(ctx)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, p := range ps {
			if !p.ReadOnly {
				t.Errorf("%s is not read-only", p.Name)
			}
			full, err := lib.Playlist(ctx, p.ID)
			if err != nil {
				t.Fatal(err)
			}
			ts := make([]string, 0, len(full.Tracks))
			for _, tr := range full.Tracks {
				ts = append(ts, tr.Title)
			}
			out[p.Name] = strings.Join(ts, ", ")
		}
		return out
	}
	got := titles()
	if len(got) != 2 || got["Best"] != "Song 02, Song 01" || got["mix"] != "Song 01" {
		t.Fatalf("imported %v", got)
	}

	// An unchanged rescan changes nothing.
	before, _ := store.SystemUpdateID(ctx, e.db.R)
	if err := e.sc.ScanAll(ctx, false); err != nil {
		t.Fatal(err)
	}
	if after, _ := store.SystemUpdateID(ctx, e.db.R); after != before {
		t.Errorf("an unchanged rescan bumped the update ID: %d -> %d", before, after)
	}

	// Rescanning only the playlists folder updates its playlist and leaves the others.
	write(filepath.Join(lists, "best.m3u8"), "#PLAYLIST:Best\n../Artist/Album/01.flac\n")
	roots, err := e.sc.Roots(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.sc.ScanDirs(ctx, roots[0], []string{lists}); err != nil {
		t.Fatal(err)
	}
	if got := titles(); got["Best"] != "Song 01" || got["mix"] != "Song 01" {
		t.Fatalf("after editing the file: %v", got)
	}

	// A deleted file takes its playlist with it.
	if err := os.Remove(filepath.Join(e.dir, "mix.m3u")); err != nil {
		t.Fatal(err)
	}
	if err := e.sc.ScanAll(ctx, false); err != nil {
		t.Fatal(err)
	}
	if got := titles(); len(got) != 1 || got["Best"] != "Song 01" {
		t.Fatalf("after deleting a file: %v", got)
	}
}

// playlistRows returns every playlist as "id name: track count", in order.
func playlistRows(t *testing.T, e *env) []string {
	t.Helper()
	rows, err := e.db.R.Query(`SELECT p.id || ' ' || p.name || ': ' || COUNT(i.track_id) FROM playlist p
		LEFT JOIN playlist_item i ON i.playlist_id = p.id GROUP BY p.id ORDER BY p.id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var r string
		if err := rows.Scan(&r); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestUnreadablePlaylistIsKept(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs permissions to be enforced")
	}
	for _, c := range []struct {
		name   string
		locked string // made unreadable, relative to the music folder
		mode   os.FileMode
	}{
		{"file", "Lists/Sub/best.m3u", 0o644},
		{"folder", "Lists/Sub", 0o755},
		{"folder above", "Lists", 0o755},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			ctx := context.Background()
			makeTrack(t, filepath.Join(e.dir, "A", "01.flac"), map[string]string{"title": "One", "album": "X"})
			list := filepath.Join(e.dir, "Lists", "Sub", "best.m3u")
			// Its folder's name starts like the unreadable one's.
			other := filepath.Join(e.dir, "Lists 2", "other.m3u")
			for path, body := range map[string]string{list: "../../A/01.flac\n", other: "../A/01.flac\n"} {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			scan := func() []string {
				t.Helper()
				if err := e.sc.ScanAll(ctx, false); err != nil {
					t.Fatal(err)
				}
				return playlistRows(t, e)
			}
			before := scan()
			if len(before) != 2 {
				t.Fatalf("imported %q, want 2 playlists", before)
			}
			kept := before[:1] // best.m3u, which the walk finds first

			locked := filepath.Join(e.dir, filepath.FromSlash(c.locked))
			if err := os.Chmod(locked, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(locked, c.mode) })
			if err := os.Remove(other); err != nil {
				t.Fatal(err)
			}
			if got := scan(); !slices.Equal(got, kept) {
				t.Errorf("playlists = %q, want only %q", got, kept)
			}
			if st := e.sc.Status(); len(st.Errors) != 1 || st.Errors[0].Path != locked {
				t.Errorf("errors = %+v, want one for %s", st.Errors, locked)
			}

			if err := os.Chmod(locked, c.mode); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(list); err != nil {
				t.Fatal(err)
			}
			if got := scan(); len(got) != 0 {
				t.Errorf("after deleting the file: %q", got)
			}
		})
	}
}

// A file that disappears between the walk and the read keeps its playlist until the
// next scan, which no longer finds it.
func TestPlaylistGoneDuringScan(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	makeTrack(t, filepath.Join(e.dir, "A", "01.flac"), map[string]string{"title": "One", "album": "X"})
	list := filepath.Join(e.dir, "best.m3u")
	if err := os.WriteFile(list, []byte("A/01.flac\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := e.sc.ScanAll(ctx, false); err != nil {
		t.Fatal(err)
	}
	e.sc.afterWalk = func() { _ = os.Remove(list) }
	for _, want := range []int{1, 0} {
		if err := e.sc.ScanAll(ctx, false); err != nil {
			t.Fatal(err)
		}
		if got := playlistRows(t, e); len(got) != want {
			t.Errorf("playlists = %q, want %d", got, want)
		}
	}
}

// An empty folder may be the mount point of a drive that isn't mounted, so its playlists
// are kept even when it has no tracks.
func TestEmptyFolderKeepsPlaylists(t *testing.T) {
	for _, during := range []bool{false, true} {
		t.Run(fmt.Sprintf("emptied during the scan %v", during), func(t *testing.T) {
			e := newEnv(t)
			ctx := context.Background()
			// Its path starts like the other folder's, whose playlist doesn't count for it.
			alike := e.dir + " 2"
			if err := os.Mkdir(alike, 0o755); err != nil {
				t.Fatal(err)
			}
			if _, err := e.sc.AddRoot(ctx, alike); err != nil {
				t.Fatal(err)
			}
			list := filepath.Join(e.dir, "best.m3u")
			write := func(path string) {
				t.Helper()
				if err := os.WriteFile(path, []byte("../Elsewhere/01.flac\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			write(list)
			if err := e.sc.ScanAll(ctx, false); err != nil {
				t.Fatal(err)
			}
			before := playlistRows(t, e)
			if len(before) != 1 {
				t.Fatalf("imported %q, want 1 playlist", before)
			}

			empty := func() {
				if err := os.Remove(list); err != nil {
					t.Error(err)
				}
			}
			if during {
				e.sc.afterWalk = func() {
					e.sc.afterWalk = nil
					empty()
				}
			} else {
				empty()
			}
			if err := e.sc.ScanAll(ctx, false); !errors.Is(err, ErrRootUnavailable) {
				t.Errorf("scan error = %v, want ErrRootUnavailable", err)
			}
			if got := playlistRows(t, e); !slices.Equal(got, before) {
				t.Errorf("playlists = %q, want %q", got, before)
			}

			roots, err := e.sc.RootsWithAvailability(ctx)
			if err != nil {
				t.Fatal(err)
			}
			w, err := fsnotify.NewWatcher()
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			watched := map[string]bool{}
			if _, err := e.sc.watchRoots(ctx, w, watched); err != nil {
				t.Fatal(err)
			}
			for _, r := range roots {
				want := r.Path == normPath(alike)
				set, _, err := e.sc.SetRootEnabled(ctx, r.ID, true)
				if err != nil {
					t.Fatal(err)
				}
				if r.Available != want || set.Available != want || watched[r.Path] != want {
					t.Errorf("%s: listed available %v, switched %v, watched %v, want %v",
						r.Path, r.Available, set.Available, watched[r.Path], want)
				}
			}

			write(filepath.Join(e.dir, "other.txt"))
			if err := e.sc.ScanAll(ctx, false); err != nil {
				t.Fatal(err)
			}
			if got := playlistRows(t, e); len(got) != 0 {
				t.Errorf("with another file in the folder: %q, want none", got)
			}
		})
	}
}

// A music folder inside another one may be a drive that isn't mounted: scanning the outer
// folder keeps its playlists, but removes them once the inner folder has files again.
func TestNestedFolderKeepsPlaylists(t *testing.T) {
	for _, c := range []struct {
		name            string
		missing, during bool // the mount point goes too; the drive goes during the scan
		off             bool // the inner folder is switched off
	}{
		{name: "empty mount point"},
		{name: "no mount point", missing: true},
		{name: "gone during the scan", during: true},
		{name: "switched off", off: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			ctx := context.Background()
			drive := filepath.Join(e.dir, "Drive")
			write := func(path string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("../Elsewhere/01.flac\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			write(filepath.Join(drive, "inner.m3u"))
			write(filepath.Join(e.dir, "outer.m3u"))
			write(filepath.Join(e.dir, "notes.txt"))
			inner, err := e.sc.AddRoot(ctx, drive)
			if err != nil {
				t.Fatal(err)
			}
			if err := e.sc.ScanAll(ctx, false); err != nil {
				t.Fatal(err)
			}
			if got := playlistRows(t, e); len(got) != 2 {
				t.Fatalf("imported %q, want 2 playlists", got)
			}
			if c.off {
				if _, _, err := e.sc.SetRootEnabled(ctx, inner.ID, false); err != nil {
					t.Fatal(err)
				}
			}

			unmount := func() {
				if err := os.RemoveAll(drive); err != nil {
					t.Error(err)
				}
				if !c.missing {
					if err := os.Mkdir(drive, 0o755); err != nil {
						t.Error(err)
					}
				}
			}
			if c.during {
				e.sc.afterWalk = func() {
					e.sc.afterWalk = nil
					unmount()
				}
			} else {
				unmount()
			}
			if err := os.Remove(filepath.Join(e.dir, "outer.m3u")); err != nil {
				t.Fatal(err)
			}
			if err := e.sc.ScanAll(ctx, false); err != nil && !errors.Is(err, ErrRootUnavailable) {
				t.Fatal(err)
			}
			if got := playlistRows(t, e); len(got) != 1 || !strings.Contains(got[0], "inner") {
				t.Errorf("playlists = %q, want only the inner folder's", got)
			}

			write(filepath.Join(drive, "other.txt"))
			e.sc.rescan(ctx, map[string]bool{drive: true})
			want := 0
			if c.off {
				want = 1 // a switched-off folder isn't scanned
			}
			if got := playlistRows(t, e); len(got) != want {
				t.Errorf("with another file in the inner folder: %q, want %d", got, want)
			}
		})
	}
}

// Removing a music folder removes the playlists imported from it, but not those another
// folder has or the ones made by the user.
func TestRemovedFolderPlaylists(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	alike, inner := e.dir+" 2", filepath.Join(e.dir, "Inner")
	ids := map[string]int64{}
	for _, dir := range []string{alike, inner} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		r, err := e.sc.AddRoot(ctx, dir)
		if err != nil {
			t.Fatal(err)
		}
		ids[dir] = r.ID
	}
	for _, dir := range []string{e.dir, alike, inner} {
		list := filepath.Join(dir, "in "+filepath.Base(dir)+".m3u")
		if err := os.WriteFile(list, []byte("../Elsewhere/01.flac\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	add := func(name string, source any) {
		t.Helper()
		if _, err := e.db.W.Exec(`INSERT INTO playlist(name, source_path, created_at, updated_at)
			VALUES (?, ?, 0, 0)`, name, source); err != nil {
			t.Fatal(err)
		}
	}
	check := func(when string, want ...string) {
		t.Helper()
		rows := playlistRows(t, e)
		got := make([]string, 0, len(rows))
		for _, r := range rows {
			_, name, _ := strings.Cut(strings.TrimSuffix(r, ": 0"), " ")
			got = append(got, name)
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s: playlists = %q, want %q", when, got, want)
		}
	}
	scan := func() {
		t.Helper()
		if err := e.sc.ScanAll(ctx, false); err != nil {
			t.Fatal(err)
		}
	}
	remove := func(id int64) {
		t.Helper()
		if err := e.sc.RemoveRoot(ctx, id); err != nil {
			t.Fatal(err)
		}
	}

	add("by hand", nil)
	add("left behind", e.dir+" 3"+string(filepath.Separator)+"old.m3u")
	scan()
	check("after a scan", "by hand", "in Inner", "in music", "in music 2")
	remove(ids[alike])
	check("folder removed", "by hand", "in Inner", "in music")
	remove(ids[inner])
	scan()
	check("inner folder removed", "by hand", "in Inner", "in music")
	remove(1)
	check("every folder removed", "by hand")
}

func TestAlbumPlaylist(t *testing.T) {
	for _, c := range []struct {
		entries []string
		want    bool
	}{
		{[]string{"/m/A/01.flac", "/m/A/02.flac"}, true},
		{nil, true},
		{[]string{"/m/A/01.flac", "/m/B/01.flac"}, false},
		{[]string{"/m/A/CD1/01.flac", "/m/A/Disc 2/01.flac"}, true},
		{[]string{"/m/A/Bonus/01.flac"}, false},
		{[]string{"/m/A/CD1/X/01.flac"}, false},
	} {
		if got := albumPlaylist("/m/A/playlist.m3u", playlistFile{entries: c.entries}); got != c.want {
			t.Errorf("albumPlaylist(%q) = %v, want %v", c.entries, got, c.want)
		}
	}
}
