package scanner

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/brassy/brassy/internal/artwork"
	"github.com/brassy/brassy/internal/events"
	"github.com/brassy/brassy/internal/library"
	"github.com/brassy/brassy/internal/scanner/meta"
	"github.com/brassy/brassy/internal/store"
)

func ffmpeg(t *testing.T, args ...string) {
	t.Helper()
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	full := append([]string{"-nostdin", "-hide_banner", "-loglevel", "error", "-y"}, args...)
	if out, err := exec.Command(bin, full...).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg %v: %v\n%s", args, err, out)
	}
}

// makeTrack writes a short tagged FLAC file.
func makeTrack(t *testing.T, path string, tags map[string]string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	args := make([]string, 0, 6+2*len(tags)+3)
	args = append(args, "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=44100:duration=0.3", "-ac", "2")
	for k, v := range tags {
		args = append(args, "-metadata", k+"="+v)
	}
	ffmpeg(t, append(args, "-c:a", "flac", path)...)
}

type env struct {
	db  *store.DB
	sc  *Scanner
	dir string
	bus *events.Bus
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := store.Open(ctx, filepath.Join(tmp, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	bus := events.New()
	art := artwork.New(db, tmp, zerolog.Nop())
	sc := New(db, art, bus, zerolog.Nop(), Options{})
	music := filepath.Join(tmp, "music")
	if err := os.MkdirAll(music, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := sc.SyncRoots(ctx, []string{music}); err != nil {
		t.Fatal(err)
	}
	return &env{db: db, sc: sc, dir: music, bus: bus}
}

func (e *env) count(t *testing.T, table string) int {
	t.Helper()
	var n int
	if err := e.db.R.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestScanLibrary(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	for disc := 1; disc <= 2; disc++ {
		for tr := 1; tr <= 2; tr++ {
			makeTrack(
				t,
				filepath.Join(e.dir, "Artist A", "Album One", fmt.Sprintf("CD%d", disc), fmt.Sprintf("%02d.flac", tr)),
				map[string]string{
					"title": fmt.Sprintf("Song %d-%d", disc, tr), "artist": "Artist A", "album": "Album One",
					"track": fmt.Sprint(tr), "date": "2001", "genre": "Rock",
				},
			)
		}
	}
	// A compilation: two different track artists, no album artist.
	for i, a := range []string{"Artist B", "Artist C"} {
		makeTrack(t, filepath.Join(e.dir, "Comp", fmt.Sprintf("%02d.flac", i+1)), map[string]string{
			"title": "Comp " + a, "artist": a, "album": "Hits", "compilation": "1", "genre": "Pop",
		})
	}
	// Untagged file in its own folder, plus folder art.
	makeTrack(t, filepath.Join(e.dir, "Loose", "untitled.flac"), nil)
	ffmpeg(
		t,
		"-f",
		"lavfi",
		"-i",
		"color=c=0x2255aa:s=32x32",
		"-frames:v",
		"1",
		filepath.Join(e.dir, "Artist A", "Album One", "cover.png"),
	)
	// Hidden and unsupported files are ignored.
	if err := os.WriteFile(filepath.Join(e.dir, "Loose", "._untitled.flac"), []byte("junk"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.dir, "Loose", "notes.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	sub := e.bus.Subscribe(100)
	defer sub.Close()
	if err := e.sc.ScanAll(ctx, false); err != nil {
		t.Fatal(err)
	}
	if st := e.sc.Status(); st.Running || st.Added != 7 || len(st.Errors) != 0 {
		t.Fatalf("status = %+v", st)
	}
	if n := e.count(t, "track"); n != 7 {
		t.Fatalf("tracks = %d", n)
	}
	if n := e.count(t, "album"); n != 3 {
		t.Fatalf("albums = %d, want 3", n)
	}
	var discs, tracks int
	var artID *int64
	var best string
	if err := e.db.R.QueryRow(`SELECT disc_count, track_count, artwork_id, best_format FROM album WHERE title = 'Album One'`).
		Scan(&discs, &tracks, &artID, &best); err != nil {
		t.Fatal(err)
	}
	if discs != 2 || tracks != 4 || artID == nil || best != "FLAC 16/44.1" {
		t.Errorf("Album One: discs=%d tracks=%d art=%v best=%q", discs, tracks, artID, best)
	}
	var compArtist string
	if err := e.db.R.QueryRow(`SELECT album_artist FROM album WHERE title = 'Hits'`).Scan(&compArtist); err != nil {
		t.Fatal(err)
	}
	if compArtist != VariousArtists {
		t.Errorf("compilation album artist = %q", compArtist)
	}
	var loose string
	if err := e.db.R.QueryRow(`SELECT a.title FROM album a JOIN track t ON t.album_id = a.id WHERE t.title = 'untitled'`).
		Scan(&loose); err != nil {
		t.Fatal(err)
	}
	if loose != "Loose" {
		t.Errorf("untagged album title = %q", loose)
	}
	var hits int
	if err := e.db.R.QueryRow(`SELECT COUNT(*) FROM track_fts WHERE track_fts MATCH 'comp*'`).Scan(&hits); err != nil {
		t.Fatal(err)
	}
	if hits != 2 {
		t.Errorf("fts hits = %d", hits)
	}
	if err := e.db.R.QueryRow(`SELECT COUNT(*) FROM artist_fts WHERE artist_fts MATCH 'various'`).
		Scan(&hits); err != nil ||
		hits != 1 {
		t.Errorf("artist fts hits = %d, %v", hits, err)
	}
	gotChanged := false
	for {
		c, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
		ev, err := sub.Next(c)
		cancel()
		if err != nil {
			break
		}
		gotChanged = gotChanged || ev.Type == events.LibraryChanged
	}
	if !gotChanged {
		t.Error("no library.changed event")
	}

	// An unchanged rescan parses nothing.
	updateID, _ := store.SystemUpdateID(ctx, e.db.R)
	if err := e.sc.ScanAll(ctx, false); err != nil {
		t.Fatal(err)
	}
	if st := e.sc.Status(); st.Added+st.Updated+st.Removed != 0 || st.Total != 7 {
		t.Fatalf("rescan status = %+v", st)
	}
	if id, _ := store.SystemUpdateID(ctx, e.db.R); id != updateID {
		t.Errorf("unchanged rescan bumped the update id")
	}

	// Removing a compilation track keeps the album; removing both deletes it and its artists.
	if err := os.RemoveAll(filepath.Join(e.dir, "Comp")); err != nil {
		t.Fatal(err)
	}
	if err := e.sc.ScanAll(ctx, false); err != nil {
		t.Fatal(err)
	}
	if st := e.sc.Status(); st.Removed != 2 {
		t.Fatalf("removed = %d", st.Removed)
	}
	if n := e.count(t, "album"); n != 2 {
		t.Errorf("albums after delete = %d", n)
	}
	var orphans int
	_ = e.db.R.QueryRow(`SELECT COUNT(*) FROM artist WHERE name IN ('Artist B', 'Artist C', 'Various Artists')`).
		Scan(&orphans)
	if orphans != 0 {
		t.Errorf("orphan artists = %d", orphans)
	}
	if n := e.count(t, "genre"); n != 1 {
		t.Errorf("genres = %d, want 1", n)
	}

	// A full scan re-parses everything.
	if err := e.sc.ScanAll(ctx, true); err != nil {
		t.Fatal(err)
	}
	if st := e.sc.Status(); st.Updated != 5 {
		t.Errorf("full rescan updated = %d", st.Updated)
	}
}

func TestNameKeys(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	// A genre row left by migration 00003, whose interim key differs from the scanner's.
	if _, err := e.db.W.Exec(`INSERT INTO genre(name, name_key) VALUES ('Hip  Hop', 'hip  hop')`); err != nil {
		t.Fatal(err)
	}
	makeTrack(t, filepath.Join(e.dir, "A", "01.flac"), map[string]string{
		"title": "One", "artist": "Dżem", "album": "A", "genre": "HIP  HOP",
	})
	if err := e.sc.ScanAll(ctx, false); err != nil {
		t.Fatal(err)
	}
	// A later scan meets the same names with different non-ASCII case and spacing.
	makeTrack(t, filepath.Join(e.dir, "B", "01.flac"), map[string]string{
		"title": "Two", "artist": "DŻEM", "album": "B", "genre": "hip hop",
	})
	if err := e.sc.ScanAll(ctx, false); err != nil {
		t.Fatal(err)
	}
	if n := e.count(t, "artist"); n != 1 {
		t.Errorf("artists = %d, want 1", n)
	}
	var genres []string
	rows, err := e.db.R.Query(`SELECT name || '|' || name_key FROM genre`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var g string
		_ = rows.Scan(&g)
		genres = append(genres, g)
	}
	if len(genres) != 1 || genres[0] != "Hip  Hop|hip hop" {
		t.Errorf("genres = %q, want the adopted row with the scanner key", genres)
	}
}

func TestWatch(t *testing.T) {
	e := newEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := e.sc.ScanAll(ctx, false); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = e.sc.Watch(ctx, 0, 200*time.Millisecond)
	}()
	time.Sleep(200 * time.Millisecond) // let the watcher register

	// Write the file elsewhere and move it in, as a file manager would.
	tmp := filepath.Join(t.TempDir(), "x.flac")
	makeTrack(t, tmp, map[string]string{"title": "Watched", "album": "New", "artist": "W"})
	dst := filepath.Join(e.dir, "New Album", "01.flac")
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := os.Rename(tmp, dst); err != nil {
		t.Fatal(err)
	}
	for e.count(t, "track") != 1 {
		if time.Since(start) > 5*time.Second {
			t.Fatal("new file did not appear within 5 s")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err := os.Remove(dst); err != nil {
		t.Fatal(err)
	}
	for e.count(t, "track") != 0 {
		if time.Since(start) > 10*time.Second {
			t.Fatal("deleted file was not pruned")
		}
		time.Sleep(50 * time.Millisecond)
	}
	cancel()
	<-done
}

func TestWatchIgnoresRecycleFolders(t *testing.T) {
	e := newEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := e.sc.ScanAll(ctx, false); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = e.sc.Watch(ctx, 0, 100*time.Millisecond)
	}()
	time.Sleep(200 * time.Millisecond) // let the watcher register

	// moveIn moves a folder that already holds a track into the music folder.
	moveIn := func(name string) {
		t.Helper()
		tmp := filepath.Join(t.TempDir(), name)
		makeTrack(t, filepath.Join(tmp, "01.flac"), map[string]string{"title": name, "album": name})
		if err := os.Rename(tmp, filepath.Join(e.dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	moveIn("#recycle")
	moveIn("$RECYCLE.BIN")
	// A folder moved in a debounce later shows the watcher has had its chance.
	time.Sleep(300 * time.Millisecond)
	moveIn("Marker")
	start := time.Now()
	for e.count(t, "track WHERE title = 'Marker'") != 1 {
		if time.Since(start) > 5*time.Second {
			t.Fatal("Marker did not appear within 5 s")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if n := e.count(t, "track"); n != 1 {
		t.Errorf("tracks = %d, want only the one outside the recycle folders", n)
	}
	cancel()
	<-done
}

func TestGroupKey(t *testing.T) {
	cases := []struct {
		mb, artist, album string
		comp              bool
		rel               string
		split             bool
		want              string
	}{
		{"ABC", "x", "y", false, "", false, "mb:abc"},
		{"", "The  Band", " Album ", false, "a", false, "tag:the band|album"},
		{"", "", "Hits", true, "a", false, "tag:various artists|hits"},
		{"", "X", "Y", false, "X/Y/CD2", true, "tag:x|y|X/Y"},
		{"", "ＡＢＣ", "y", false, "", false, "tag:abc|y"},
	}
	for _, c := range cases {
		if got := GroupKey(c.mb, c.artist, c.album, c.comp, c.rel, c.split); got != c.want {
			t.Errorf("GroupKey(%q,%q,%q) = %q, want %q", c.mb, c.artist, c.album, got, c.want)
		}
	}
	if SortName("The Beatles") != "Beatles, The" || SortName("Theory") != "Theory" {
		t.Error("SortName")
	}
	if got := minimalDirs([]string{"/a/b", "/a", "/c", "/a/b/c"}); len(got) != 2 {
		t.Errorf("minimalDirs = %v", got)
	}
}

func TestMissingRootKeepsTracks(t *testing.T) {
	ctx := context.Background()
	for _, replace := range []string{"missing", "empty"} {
		t.Run(replace, func(t *testing.T) {
			e := newEnv(t)
			makeTrack(
				t,
				filepath.Join(e.dir, "A", "Album", "01.flac"),
				map[string]string{"title": "One", "artist": "A", "album": "Album"},
			)
			makeTrack(
				t,
				filepath.Join(e.dir, "A", "Album", "02.flac"),
				map[string]string{"title": "Two", "artist": "A", "album": "Album"},
			)
			if err := e.sc.ScanAll(ctx, false); err != nil {
				t.Fatal(err)
			}
			if _, err := e.db.W.Exec(
				`INSERT INTO track_stats(track_id, play_count, starred_at) SELECT id, 3, 1 FROM track WHERE title = 'One'`,
			); err != nil {
				t.Fatal(err)
			}
			if _, err := e.db.W.Exec(`INSERT INTO playlist(id, name, created_at, updated_at) VALUES(1, 'P', 1, 1);
				INSERT INTO playlist_item(playlist_id, position, track_id) SELECT 1, 0, id FROM track WHERE title = 'One'`); err != nil {
				t.Fatal(err)
			}

			away := e.dir + ".away"
			if err := os.Rename(e.dir, away); err != nil {
				t.Fatal(err)
			}
			if replace == "empty" {
				if err := os.Mkdir(e.dir, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			err := e.sc.ScanAll(ctx, false)
			if !errors.Is(err, ErrRootUnavailable) {
				t.Fatalf("scan error = %v, want ErrRootUnavailable", err)
			}
			if st := e.sc.Status(); len(st.Errors) != 1 || st.Removed != 0 {
				t.Errorf("status = %+v", st)
			}
			if n := e.count(t, "track"); n != 2 {
				t.Errorf("tracks = %d, want 2", n)
			}
			if n := e.count(t, "album"); n != 1 {
				t.Errorf("albums = %d, want 1", n)
			}
			if n := e.count(t, "track_stats WHERE starred_at IS NOT NULL"); n != 1 {
				t.Errorf("starred = %d, want 1", n)
			}
			if n := e.count(t, "playlist_item"); n != 1 {
				t.Errorf("playlist items = %d, want 1", n)
			}
			roots, err := e.sc.RootsWithAvailability(ctx)
			if err != nil || len(roots) != 1 || roots[0].Available {
				t.Errorf("roots = %+v, %v; want available false", roots, err)
			}
			// A directory-limited rescan, as the watcher does, is refused too.
			if err := e.sc.ScanDirs(
				ctx,
				roots[0],
				[]string{filepath.Join(e.dir, "A")},
			); !errors.Is(
				err,
				ErrRootUnavailable,
			) {
				t.Errorf("ScanDirs error = %v", err)
			}

			// Back in place: nothing changed.
			if err := os.RemoveAll(e.dir); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(away, e.dir); err != nil {
				t.Fatal(err)
			}
			if err := e.sc.ScanAll(ctx, false); err != nil {
				t.Fatal(err)
			}
			if st := e.sc.Status(); st.Added+st.Updated+st.Removed != 0 {
				t.Errorf("status after restore = %+v", st)
			}
			if roots, _ := e.sc.RootsWithAvailability(ctx); len(roots) != 1 || !roots[0].Available {
				t.Errorf("roots after restore = %+v", roots)
			}
		})
	}
}

func TestEmptyNewRootScans(t *testing.T) {
	e := newEnv(t)
	if err := e.sc.ScanAll(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	roots, err := e.sc.RootsWithAvailability(context.Background())
	if err != nil || len(roots) != 1 || !roots[0].Available {
		t.Errorf("roots = %+v, %v; want available", roots, err)
	}
}

func TestSyncRootsKeepsMissingFolder(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	later := filepath.Join(filepath.Dir(e.dir), "later")
	if err := e.sc.SyncRoots(ctx, []string{e.dir, later}); err != nil {
		t.Fatalf("SyncRoots with a missing folder: %v", err)
	}
	roots, err := e.sc.RootsWithAvailability(ctx)
	if err != nil || len(roots) != 2 {
		t.Fatalf("roots = %+v, %v", roots, err)
	}
	for _, r := range roots {
		if want := r.Path != later; r.Available != want {
			t.Errorf("%s available = %v, want %v", r.Path, r.Available, want)
		}
	}
	if err := e.sc.ScanAll(ctx, false); !errors.Is(err, ErrRootUnavailable) {
		t.Errorf("scan error = %v, want ErrRootUnavailable", err)
	}

	// Once mounted, the folder is scanned.
	makeTrack(t, filepath.Join(later, "Album", "01.flac"), map[string]string{"title": "One", "album": "Album"})
	if err := e.sc.ScanAll(ctx, false); err != nil {
		t.Fatal(err)
	}
	if n := e.count(t, "track"); n != 1 {
		t.Errorf("tracks = %d, want 1", n)
	}

	// A file is still refused, and so is a missing folder added in Settings.
	file := filepath.Join(later, "Album", "01.flac")
	if err := e.sc.SyncRoots(ctx, []string{file}); err == nil {
		t.Error("SyncRoots accepted a file")
	}
	if _, err := e.sc.AddRoot(ctx, filepath.Join(later, "nope")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("AddRoot of a missing folder: %v", err)
	}
}

func TestMissingSubfolderRemovesTracks(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	makeTrack(t, filepath.Join(e.dir, "A", "01.flac"), map[string]string{"title": "One", "album": "X"})
	makeTrack(t, filepath.Join(e.dir, "B", "01.flac"), map[string]string{"title": "Two", "album": "Y"})
	if err := e.sc.ScanAll(ctx, false); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(e.dir, "A")); err != nil {
		t.Fatal(err)
	}
	if err := e.sc.ScanAll(ctx, false); err != nil {
		t.Fatal(err)
	}
	if n := e.count(t, "track"); n != 1 {
		t.Errorf("tracks = %d, want 1", n)
	}
}

func TestRootGoneDuringScanKeepsTracks(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	makeTrack(t, filepath.Join(e.dir, "A", "01.flac"), map[string]string{"title": "One", "album": "X"})
	makeTrack(t, filepath.Join(e.dir, "A", "02.flac"), map[string]string{"title": "Two", "album": "X"})
	if err := e.sc.ScanAll(ctx, false); err != nil {
		t.Fatal(err)
	}
	// The share drops after the walk: one file is gone, one is new, and the root is empty.
	makeTrack(t, filepath.Join(e.dir, "A", "03.flac"), map[string]string{"title": "Three", "album": "X"})
	e.sc.afterWalk = func() {
		_ = os.RemoveAll(e.dir)
		_ = os.Mkdir(e.dir, 0o755)
	}
	if err := os.Remove(filepath.Join(e.dir, "A", "02.flac")); err != nil {
		t.Fatal(err)
	}
	updateID, _ := store.SystemUpdateID(ctx, e.db.R)
	err := e.sc.ScanAll(ctx, false)
	e.sc.afterWalk = nil
	if !errors.Is(err, ErrRootUnavailable) {
		t.Fatalf("scan error = %v, want ErrRootUnavailable", err)
	}
	if n := e.count(t, "track"); n != 3 {
		t.Errorf("tracks = %d, want 3", n)
	}
	// What was written is finalized.
	var tracks int
	if err := e.db.R.QueryRow(`SELECT track_count FROM album WHERE title = 'X'`).
		Scan(&tracks); err != nil ||
		tracks != 3 {
		t.Errorf("album track_count = %d, %v; want 3", tracks, err)
	}
	if id, _ := store.SystemUpdateID(ctx, e.db.R); id == updateID {
		t.Errorf("update id not bumped")
	}
}

func TestUnreadableFolderKeepsTracks(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs permissions to be enforced")
	}
	e := newEnv(t)
	ctx := context.Background()
	makeTrack(t, filepath.Join(e.dir, "A", "01.flac"), map[string]string{"title": "One", "album": "X"})
	makeTrack(t, filepath.Join(e.dir, "B", "01.flac"), map[string]string{"title": "Two", "album": "Y"})
	makeTrack(t, filepath.Join(e.dir, "BB", "01.flac"), map[string]string{"title": "Three", "album": "Z"})
	if err := e.sc.ScanAll(ctx, false); err != nil {
		t.Fatal(err)
	}
	b := filepath.Join(e.dir, "B")
	if err := os.Chmod(b, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(b, 0o755) })
	// A sibling whose name starts the same is still pruned when really gone.
	if err := os.RemoveAll(filepath.Join(e.dir, "BB")); err != nil {
		t.Fatal(err)
	}
	if err := e.sc.ScanAll(ctx, false); err != nil {
		t.Fatal(err)
	}
	if n := e.count(t, "track"); n != 2 {
		t.Errorf("tracks = %d, want 2 (B kept, BB pruned)", n)
	}
	if st := e.sc.Status(); len(st.Errors) != 1 || st.Errors[0].Path != b {
		t.Errorf("errors = %+v", st.Errors)
	}
}

// An album that spans an enabled and a switched-off music folder counts only the tracks of
// the enabled one. An album whose tracks are all in the switched-off folder drops to zero but
// is not collected, nor are its artist, genre and artwork, so switching the folder back on
// restores them.
func TestAlbumAggregatesCountVisibleTracks(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.W.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO library_root(id, path, name) VALUES (1, '/a', 'A'), (2, '/b', 'B')`)
	exec(`INSERT INTO artwork(id, hash, source, mime) VALUES
		(1, 'h1', 'folder', 'image/jpeg'), (2, 'h2', 'folder', 'image/jpeg'), (3, 'h3', 'folder', 'image/jpeg')`)
	exec(`INSERT INTO album(id, title, sort_title, album_artist, group_key, added_at, updated_at) VALUES
		(1, 'Split', 'Split', 'X', 'k1', 0, 0), (2, 'Gone', 'Gone', 'Hidden', 'k2', 0, 0)`)
	exec(`INSERT INTO artist(id, name, sort_name, name_key) VALUES (1, 'Hidden', 'Hidden', 'hidden')`)
	exec(`INSERT INTO album_artist(album_id, artist_id, position) VALUES (2, 1, 0)`)
	exec(`INSERT INTO genre(id, name, name_key) VALUES (1, 'Rock', 'rock')`)
	for _, tr := range []struct{ id, root, album, disc, year, depth, art int }{
		{1, 2, 1, 1, 1990, 24, 1}, // hidden: first disc, earliest year, hi-res, first artwork
		{2, 1, 1, 2, 2001, 16, 2},
		{3, 1, 1, 2, 2002, 16, 2},
		{4, 2, 2, 1, 1995, 16, 3}, // album 2 is all in the switched-off folder
		{5, 2, 2, 1, 1995, 16, 3},
	} {
		exec(
			`INSERT INTO track(id, root_id, path, rel_dir, size, mtime, album_id, title, artist, track_no, disc_no, year,
			duration_ms, codec, container, mime, sample_rate, bit_depth, lossless, artwork_id, added_at, updated_at)
			VALUES (?, ?, ?, '', 1, 0, ?, 't', 'X', 1, ?, ?, 60000, 'flac', 'flac', 'audio/flac', 96000, ?, 1, ?, ?, 0)`,
			tr.id,
			tr.root,
			fmt.Sprintf("/%d/%d.flac", tr.root, tr.id),
			tr.album,
			tr.disc,
			tr.year,
			tr.depth,
			tr.art,
			tr.id,
		)
	}
	exec(
		`INSERT INTO track_artist(track_id, artist_id, role, position) VALUES (4, 1, 'artist', 0), (5, 1, 'artist', 0)`,
	)
	exec(`INSERT INTO track_genre(track_id, genre_id) VALUES (4, 1)`)
	finalizeAll := func() {
		t.Helper()
		if err := db.InTx(ctx, func(tx *sql.Tx) error { return finalize(ctx, tx, nil) }); err != nil {
			t.Fatal(err)
		}
	}
	type agg struct {
		tracks, discs, year int
		duration, added     int64
		art                 sql.NullInt64
		format              string
	}
	read := func(id int) agg {
		t.Helper()
		var a agg
		if err := db.R.QueryRow(`SELECT track_count, disc_count, IFNULL(year, 0), duration_ms, added_at, artwork_id,
			IFNULL(best_format, '') FROM album WHERE id = ?`, id).Scan(&a.tracks, &a.discs, &a.year, &a.duration, &a.added,
			&a.art, &a.format); err != nil {
			t.Fatalf("album %d: %v", id, err)
		}
		return a
	}
	count := func(q string) int {
		t.Helper()
		var n int
		if err := db.R.QueryRow(q).Scan(&n); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return n
	}
	art := func(id int64) sql.NullInt64 { return sql.NullInt64{Int64: id, Valid: true} }

	exec(`UPDATE library_root SET enabled = 0 WHERE id = 2`)
	finalizeAll()
	if got, want := read(1), (agg{2, 2, 2001, 120000, 2, art(2), "FLAC 16/96"}); got != want {
		t.Errorf("album 1 switched off: %+v, want %+v", got, want)
	}
	if got, want := read(2), (agg{0, 1, 0, 0, 0, sql.NullInt64{}, ""}); got != want {
		t.Errorf("album 2 switched off: %+v, want %+v", got, want)
	}
	for q, want := range map[string]int{
		`SELECT COUNT(*) FROM track`:                       5,
		`SELECT COUNT(*) FROM album WHERE id = 2`:          1,
		`SELECT COUNT(*) FROM artist WHERE id = 1`:         1,
		`SELECT COUNT(*) FROM genre WHERE id = 1`:          1,
		`SELECT COUNT(*) FROM artwork WHERE id = 3`:        1,
		`SELECT COUNT(*) FROM visible_album WHERE id = 2`:  0,
		`SELECT COUNT(*) FROM visible_artist WHERE id = 1`: 0,
		`SELECT COUNT(*) FROM artist_fts WHERE rowid = 1`:  1,
		`SELECT COUNT(*) FROM album_fts WHERE rowid = 2`:   1,
	} {
		if got := count(q); got != want {
			t.Errorf("switched off: %s = %d, want %d", q, got, want)
		}
	}

	exec(`UPDATE library_root SET enabled = 1 WHERE id = 2`)
	finalizeAll()
	if got, want := read(1), (agg{3, 2, 1990, 180000, 1, art(1), "FLAC 24/96"}); got != want {
		t.Errorf("album 1 switched on: %+v, want %+v", got, want)
	}
	if got, want := read(2), (agg{2, 1, 1995, 120000, 4, art(3), "FLAC 16/96"}); got != want {
		t.Errorf("album 2 switched on: %+v, want %+v", got, want)
	}
	for q, want := range map[string]int{
		`SELECT COUNT(*) FROM visible_album WHERE id = 2`:                                                      1,
		`SELECT COUNT(*) FROM visible_artist WHERE id = 1`:                                                     1,
		`SELECT COUNT(*) FROM track_genre tg JOIN visible_track t ON t.id = tg.track_id WHERE tg.genre_id = 1`: 1,
	} {
		if got := count(q); got != want {
			t.Errorf("switched on: %s = %d, want %d", q, got, want)
		}
	}
}

func TestSetRootEnabled(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	makeTrack(
		t,
		filepath.Join(e.dir, "A", "01.flac"),
		map[string]string{"title": "One", "artist": "A", "album": "Album"},
	)
	makeTrack(
		t,
		filepath.Join(e.dir, "A", "02.flac"),
		map[string]string{"title": "Two", "artist": "A", "album": "Album"},
	)
	if err := e.sc.ScanAll(ctx, false); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.W.Exec(
		`INSERT INTO track_stats(track_id, play_count, starred_at) SELECT id, 3, 1 FROM track WHERE title = 'One'`,
	); err != nil {
		t.Fatal(err)
	}
	roots, err := e.sc.Roots(ctx)
	if err != nil {
		t.Fatal(err)
	}
	id := roots[0].ID
	updateID := func() int64 {
		t.Helper()
		v, err := store.SystemUpdateID(ctx, e.db.R)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	changedAt := func() int64 {
		t.Helper()
		v, err := store.GetKV(ctx, e.db.R, store.KeyLibraryChangedAt)
		if err != nil {
			t.Fatal(err)
		}
		if v == "" {
			return 0
		}
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	albumTracks := func() int {
		t.Helper()
		var n int
		if err := e.db.R.QueryRow(`SELECT track_count FROM album`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	sub := e.bus.Subscribe(10)
	defer sub.Close()

	before := updateID()
	r, changed, err := e.sc.SetRootEnabled(ctx, id, false)
	if err != nil || !changed || r.Enabled || !r.Available || r.ID != id || r.Path != e.dir {
		t.Fatalf("switch off = %+v, %v, %v", r, changed, err)
	}
	if n := e.count(t, "visible_track"); n != 0 {
		t.Errorf("visible tracks = %d, want 0", n)
	}
	if n := e.count(t, "track"); n != 2 {
		t.Errorf("tracks = %d, want 2", n)
	}
	if n := albumTracks(); n != 0 {
		t.Errorf("album track_count = %d, want 0 after finalize", n)
	}
	if got := updateID(); got <= before {
		t.Errorf("update id = %d, want more than %d", got, before)
	}
	evCtx, evCancel := context.WithTimeout(ctx, time.Second)
	ev, err := sub.Next(evCtx)
	evCancel()
	if err != nil || ev.Type != events.LibraryChanged {
		t.Errorf("event = %v, %v; want library.changed", ev.Type, err)
	}
	offAt := changedAt()
	var newest int64
	if err := e.db.R.QueryRow(`SELECT MAX(updated_at) FROM track`).Scan(&newest); err != nil {
		t.Fatal(err)
	}
	if offAt <= newest {
		t.Errorf("library_changed_at = %d, want after the newest track change %d", offAt, newest)
	}

	// The same state again writes nothing.
	before = updateID()
	if _, changed, err := e.sc.SetRootEnabled(ctx, id, false); err != nil || changed {
		t.Errorf("no-op switch = %v, %v", changed, err)
	}
	if updateID() != before || changedAt() != offAt {
		t.Error("a no-op switch bumped the update id or the change time")
	}

	// A scan leaves a switched-off root alone.
	if err := e.sc.ScanAll(ctx, false); err != nil {
		t.Fatal(err)
	}
	if n := e.count(t, "track"); n != 2 {
		t.Errorf("tracks after scan = %d, want 2", n)
	}

	r, changed, err = e.sc.SetRootEnabled(ctx, id, true)
	if err != nil || !changed || !r.Enabled {
		t.Fatalf("switch on = %+v, %v, %v", r, changed, err)
	}
	if n := e.count(t, "visible_track"); n != 2 {
		t.Errorf("visible tracks = %d, want 2", n)
	}
	if n := albumTracks(); n != 2 {
		t.Errorf("album track_count = %d, want 2", n)
	}
	if n := e.count(t, "track_stats WHERE starred_at IS NOT NULL AND play_count = 3"); n != 1 {
		t.Errorf("starred = %d, want 1", n)
	}
	if got := updateID(); got <= before {
		t.Errorf("update id = %d, want more than %d", got, before)
	}
	// Switched off and on within a second, the change time still moves.
	if onAt := changedAt(); onAt <= offAt {
		t.Errorf("library_changed_at = %d after %d, want later", onAt, offAt)
	}

	if _, _, err := e.sc.SetRootEnabled(ctx, 999, false); !errors.Is(err, ErrRootNotFound) {
		t.Errorf("unknown root error = %v", err)
	}
}

// The tracks of a music folder inside another one stay with the inner folder, so they survive
// its drive not being mounted, whatever scanned the outer folder last.
func TestNestedFolderKeepsTracks(t *testing.T) {
	for _, c := range []struct {
		name   string
		later  bool // the inner folder is added after the outer one was scanned
		off    bool // the inner folder is switched off
		before func(t *testing.T, e *env, drive string)
	}{
		{name: "change inside", before: func(_ *testing.T, e *env, drive string) {
			e.sc.rescan(context.Background(), map[string]bool{filepath.Join(drive, "Żółw", "Album"): true})
		}},
		{name: "change beside", before: func(_ *testing.T, e *env, _ string) {
			e.sc.rescan(context.Background(), map[string]bool{e.dir: true})
		}},
		{name: "added later", later: true},
		{name: "switched off", off: true},
		{name: "switched off, added later", later: true, off: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			ctx := context.Background()
			drive := filepath.Join(e.dir, "Dysk Ł")
			makeTrack(t, filepath.Join(drive, "Żółw", "Album", "01.flac"), map[string]string{"title": "Inner"})
			makeTrack(t, filepath.Join(drive, "02.flac"), map[string]string{"title": "Inner top"})
			makeTrack(t, filepath.Join(e.dir, "Other", "01.flac"), map[string]string{"title": "Outer"})
			scan := func() {
				t.Helper()
				if err := e.sc.ScanAll(ctx, false); err != nil && !errors.Is(err, ErrRootUnavailable) {
					t.Fatal(err)
				}
			}
			tracks := func() string {
				t.Helper()
				var got string
				if err := e.db.R.QueryRow(`SELECT group_concat(id || ' ' || title || ' in ' || root_id || ':' || rel_dir, ', ')
					FROM (SELECT * FROM track ORDER BY path)`).
					Scan(&got); err != nil {
					t.Fatal(err)
				}
				return got
			}
			if c.later {
				scan()
			}
			inner, err := e.sc.AddRoot(ctx, drive)
			if err != nil {
				t.Fatal(err)
			}
			if !c.off || !c.later {
				scan()
			}
			if c.off {
				if _, _, err := e.sc.SetRootEnabled(ctx, inner.ID, false); err != nil {
					t.Fatal(err)
				}
				scan()
			}
			if c.before != nil {
				c.before(t, e, drive)
			}

			got := tracks()
			for _, want := range []string{
				fmt.Sprintf("Inner in %d:Żółw/Album", inner.ID), fmt.Sprintf("Inner top in %d:,", inner.ID),
				"Outer in 1:Other",
			} {
				if !strings.Contains(got, want) {
					t.Errorf("tracks = %q, want %q among them", got, want)
				}
			}
			if n, want := e.count(t, "visible_track"), 3; !c.off && n != want || c.off && n != 1 {
				t.Errorf("%d visible tracks with the inner folder off %v", n, c.off)
			}
			scan()
			if st := e.sc.Status(); st.Added+st.Updated+st.Removed != 0 {
				t.Errorf("an unchanged library was rescanned: %+v", st)
			}

			if err := os.RemoveAll(drive); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(drive, 0o755); err != nil {
				t.Fatal(err)
			}
			scan()
			if after := tracks(); after != got {
				t.Errorf("with the drive not mounted: %q, want %q", after, got)
			}
		})
	}
}

func TestWatchFollowsRoots(t *testing.T) {
	e := newEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	otherDir := filepath.Join(filepath.Dir(e.dir), "other")
	if err := os.Mkdir(otherDir, 0o755); err != nil {
		t.Fatal(err)
	}
	other, err := e.sc.AddRoot(ctx, otherDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.sc.SetRootEnabled(ctx, other.ID, false); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = e.sc.Watch(ctx, 0, 100*time.Millisecond)
	}()
	time.Sleep(200 * time.Millisecond) // let the watcher register

	// moveIn writes a track elsewhere and moves it into dir, as a file manager would.
	moveIn := func(dir, title string) {
		t.Helper()
		tmp := filepath.Join(t.TempDir(), "x.flac")
		makeTrack(t, tmp, map[string]string{"title": title, "album": title, "artist": "W"})
		dst := filepath.Join(dir, title, "01.flac")
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, dst); err != nil {
			t.Fatal(err)
		}
	}
	hasTitle := func(title string) bool {
		t.Helper()
		return e.count(t, "track WHERE title = '"+title+"'") == 1
	}
	waitFor := func(title string) {
		t.Helper()
		start := time.Now()
		for !hasTitle(title) {
			if time.Since(start) > 5*time.Second {
				t.Fatalf("%s did not appear within 5 s", title)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}

	// Off: a change in the other root is ignored. The change in the watched root, a debounce
	// later, shows the watcher has had its chance.
	moveIn(otherDir, "WhileOff")
	time.Sleep(300 * time.Millisecond)
	moveIn(e.dir, "Marker1")
	waitFor("Marker1")
	if hasTitle("WhileOff") {
		t.Error("a change in a switched-off root was scanned")
	}

	if _, _, err := e.sc.SetRootEnabled(ctx, other.ID, true); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond) // let the watcher register the root
	moveIn(otherDir, "AfterOn")
	waitFor("AfterOn")

	// Off again: the root is no longer watched.
	if _, _, err := e.sc.SetRootEnabled(ctx, other.ID, false); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	moveIn(otherDir, "OffAgain")
	time.Sleep(300 * time.Millisecond)
	moveIn(e.dir, "Marker2")
	waitFor("Marker2")
	if hasTitle("OffAgain") {
		t.Error("a change in a root switched off again was scanned")
	}

	// A root added while the watcher runs is watched, and stops being watched once removed.
	addedDir := filepath.Join(filepath.Dir(e.dir), "added")
	if err := os.Mkdir(addedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	added, err := e.sc.AddRoot(ctx, addedDir)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond) // let the watcher register the root
	moveIn(addedDir, "InAdded")
	waitFor("InAdded")
	if err := e.sc.RemoveRoot(ctx, added.ID); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	moveIn(addedDir, "AfterRemove")
	time.Sleep(300 * time.Millisecond)
	moveIn(e.dir, "Marker3")
	waitFor("Marker3")
	if hasTitle("AfterRemove") {
		t.Error("a change in a removed root was scanned")
	}
	cancel()
	<-done
}

func TestWatchFollowsMissingRoot(t *testing.T) {
	e := newEnv(t)
	e.sc.rootCheck = 100 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	later := filepath.Join(filepath.Dir(e.dir), "later")
	if err := e.sc.SyncRoots(ctx, []string{later}); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = e.sc.Watch(ctx, 0, 100*time.Millisecond)
	}()
	time.Sleep(200 * time.Millisecond) // let the watcher register

	hasTitle := func(title string) bool {
		t.Helper()
		return e.count(t, "track WHERE title = '"+title+"'") == 1
	}
	waitFor := func(title string) {
		t.Helper()
		start := time.Now()
		for !hasTitle(title) {
			if time.Since(start) > 5*time.Second {
				t.Fatalf("%s did not appear within 5 s", title)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	track := func(dir, title string) {
		t.Helper()
		makeTrack(t, filepath.Join(dir, title, "01.flac"), map[string]string{"title": title, "album": title})
	}

	// The folder appears, as a drive mounted after start would: it is scanned, then watched.
	away := later + ".away"
	track(away, "First")
	if err := os.Rename(away, later); err != nil {
		t.Fatal(err)
	}
	waitFor("First")
	track(later, "Watched")
	waitFor("Watched")

	// It goes away: its tracks stay. Changes made meanwhile are read once it is back.
	if err := os.Rename(later, away); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond) // a few checks
	if n := e.count(t, "track"); n != 2 {
		t.Errorf("tracks while away = %d, want 2", n)
	}
	track(away, "WhileAway")
	if err := os.Rename(away, later); err != nil {
		t.Fatal(err)
	}
	waitFor("WhileAway")
	track(later, "WatchedAgain")
	waitFor("WatchedAgain")
	cancel()
	<-done
}

// TestLastScanAtNeverMovesBack starts each case as a database from before
// kv.library_changed_at existed, with the newest track at 2000, and deletes that track.
func TestLastScanAtNeverMovesBack(t *testing.T) {
	ctx := context.Background()
	for _, c := range []string{"remove root", "delete file"} {
		t.Run(c, func(t *testing.T) {
			e := newEnv(t)
			otherDir := filepath.Join(filepath.Dir(e.dir), "other")
			makeTrack(t, filepath.Join(e.dir, "A", "01.flac"), map[string]string{"title": "Old", "album": "A"})
			newest := filepath.Join(e.dir, "B", "01.flac")
			if c == "remove root" {
				newest = filepath.Join(otherDir, "B", "01.flac")
			}
			makeTrack(t, newest, map[string]string{"title": "New", "album": "B"})
			var other Root
			if c == "remove root" {
				var err error
				if other, err = e.sc.AddRoot(ctx, otherDir); err != nil {
					t.Fatal(err)
				}
			}
			if err := e.sc.ScanAll(ctx, false); err != nil {
				t.Fatal(err)
			}
			if _, err := e.db.W.Exec(`UPDATE track SET updated_at = CASE title WHEN 'New' THEN 2000 ELSE 1000 END;
				DELETE FROM kv WHERE key = ?`, store.KeyLibraryChangedAt); err != nil {
				t.Fatal(err)
			}
			lib := library.New(e.db)
			before, err := lib.Stats(ctx)
			if err != nil || before.LastScanAt != 2000 {
				t.Fatalf("stats before = %+v, %v", before, err)
			}

			if c == "remove root" {
				err = e.sc.RemoveRoot(ctx, other.ID)
			} else {
				if err := os.Remove(newest); err != nil {
					t.Fatal(err)
				}
				err = e.sc.ScanAll(ctx, false)
			}
			if err != nil {
				t.Fatal(err)
			}
			if n := e.count(t, "track"); n != 1 {
				t.Fatalf("tracks = %d, want 1", n)
			}
			after, err := lib.Stats(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if after.LastScanAt < before.LastScanAt {
				t.Errorf("LastScanAt = %d after deleting the newest track, was %d", after.LastScanAt, before.LastScanAt)
			}
		})
	}
}

func TestDamagedFileDoesNotStopScan(t *testing.T) {
	e := newEnv(t)
	makeTrack(t, filepath.Join(e.dir, "good.flac"), map[string]string{"title": "Good", "album": "X"})
	// An M4A file whose mvhd box is empty.
	damaged := filepath.Join(e.dir, "damaged.m4a")
	data := []byte("\x00\x00\x00\x08ftyp\x00\x00\x00\x10moov\x00\x00\x00\x08mvhd")
	// A file that makes the tag reader panic.
	panics := filepath.Join(e.dir, "panics.wav")
	for _, p := range []string{damaged, panics} {
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	readTags := e.sc.readTags
	e.sc.readTags = func(path string) (*meta.Info, error) {
		if path == panics {
			panic("malformed")
		}
		return readTags(path)
	}
	if err := e.sc.ScanAll(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if n := e.count(t, "track"); n != 1 {
		t.Errorf("tracks = %d, want the good one", n)
	}
	got := map[string]bool{}
	for _, se := range e.sc.Status().Errors {
		got[se.Path] = true
	}
	if len(got) != 2 || !got[damaged] || !got[panics] {
		t.Errorf("scan errors = %v, want both damaged files", got)
	}
}

func TestDamagedCoverKeepsTrack(t *testing.T) {
	e := newEnv(t)
	folderTrack := filepath.Join(e.dir, "Folder", "01.flac")
	makeTrack(t, folderTrack, map[string]string{"title": "Folder", "album": "X"})
	cover := filepath.Join(e.dir, "Folder", "cover.png")
	writePNG(t, cover)
	embedded := filepath.Join(e.dir, "Embedded", "01.flac")
	if err := os.MkdirAll(filepath.Dir(embedded), 0o755); err != nil {
		t.Fatal(err)
	}
	ffmpeg(t, "-i", folderTrack, "-i", cover, "-map", "0:a", "-map", "1:v", "-c", "copy",
		"-disposition:v", "attached_pic", embedded)

	e.sc.prepareArt = func([]byte, string) *artwork.Image { panic("malformed") }
	if err := e.sc.ScanAll(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if n := e.count(t, "track WHERE artwork_id IS NULL"); n != 2 {
		t.Errorf("tracks without a cover = %d, want 2", n)
	}
	got := map[string]bool{}
	for _, se := range e.sc.Status().Errors {
		got[se.Path] = true
	}
	if len(got) != 2 || !got[cover] || !got[embedded] {
		t.Errorf("scan errors = %v, want the folder image and the file with the embedded one", got)
	}
}

// trackRow is what a track is stored with, read through its links.
type trackRow struct{ title, artist, album, genre string }

func (e *env) trackRows(t *testing.T) map[string]trackRow {
	t.Helper()
	rows, err := e.db.R.Query(`SELECT t.path, t.title, al.title,
		IFNULL((SELECT group_concat(a.name) FROM track_artist ta JOIN artist a ON a.id = ta.artist_id
			WHERE ta.track_id = t.id), ''),
		IFNULL((SELECT group_concat(g.name) FROM track_genre tg JOIN genre g ON g.id = tg.genre_id
			WHERE tg.track_id = t.id), '')
		FROM track t JOIN album al ON al.id = t.album_id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[string]trackRow{}
	for rows.Next() {
		var path string
		var r trackRow
		if err := rows.Scan(&path, &r.title, &r.album, &r.artist, &r.genre); err != nil {
			t.Fatal(err)
		}
		got[filepath.Base(path)] = r
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return got
}

func (e *env) exec(t *testing.T, query string) {
	t.Helper()
	if _, err := e.db.W.Exec(query); err != nil {
		t.Fatal(err)
	}
}

// failGenre makes saving a track with the genre "Bad" fail with the given RAISE action.
func (e *env) failGenre(t *testing.T, action string) {
	t.Helper()
	e.exec(t, `CREATE TRIGGER fail_genre BEFORE INSERT ON track_genre
		WHEN NEW.genre_id IN (SELECT id FROM genre WHERE name = 'Bad')
		BEGIN SELECT RAISE(`+action+`, 'refused'); END`)
}

func (e *env) makeTrackRow(t *testing.T, name string, r trackRow) {
	t.Helper()
	makeTrack(t, filepath.Join(e.dir, name), map[string]string{
		"title": r.title, "artist": r.artist, "album": r.album, "genre": r.genre,
	})
}

func TestFailedTrackIsRetried(t *testing.T) {
	e := newEnv(t)
	e.sc.opts.Workers = 1 // files are saved in name order
	want := map[string]trackRow{
		"01.flac": {"One", "Artist A", "Album A", "Bad"},
		"02.flac": {"Two", "Artist B", "Album B", "Rock"},
		"03.flac": {"Three", "Artist A", "Album A", "Pop"},
	}
	for name, r := range want {
		e.makeTrackRow(t, name, r)
	}
	e.failGenre(t, "ABORT")
	if err := e.sc.ScanAll(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	got := e.trackRows(t)
	if len(got) != 2 || got["02.flac"] != want["02.flac"] || got["03.flac"] != want["03.flac"] {
		t.Errorf("tracks after the failure = %+v, want 02 and 03 of %+v", got, want)
	}
	if n := e.count(t, "track_fts"); n != 2 {
		t.Errorf("search entries after the failure = %d, want 2", n)
	}
	failed := filepath.Join(e.dir, "01.flac")
	if st := e.sc.Status(); st.Added != 2 || len(st.Errors) != 1 || st.Errors[0].Path != failed {
		t.Errorf("status = %+v, want 2 added and an error for %s", st, failed)
	}

	e.exec(t, `DROP TRIGGER fail_genre`)
	if err := e.sc.ScanAll(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if got := e.trackRows(t); !maps.Equal(got, want) {
		t.Errorf("tracks after the next scan = %+v, want %+v", got, want)
	}
}

func TestFailedTrackUpdateIsRetried(t *testing.T) {
	e := newEnv(t)
	e.sc.opts.Workers = 1
	before := map[string]trackRow{
		"01.flac": {"One", "Artist A", "Album A", "Rock"},
		"02.flac": {"Two", "Artist B", "Album B", "Rock"},
	}
	after := map[string]trackRow{
		"01.flac": {"One again", "Artist C", "Album C", "Bad"},
		"02.flac": {"Two again", "Artist C", "Album C", "Pop"},
	}
	for name, r := range before {
		e.makeTrackRow(t, name, r)
	}
	if err := e.sc.ScanAll(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	for name, r := range after {
		e.makeTrackRow(t, name, r)
		later := time.Now().Add(time.Hour)
		if err := os.Chtimes(filepath.Join(e.dir, name), later, later); err != nil {
			t.Fatal(err)
		}
	}
	e.failGenre(t, "ABORT")
	if err := e.sc.ScanAll(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	want := map[string]trackRow{"01.flac": before["01.flac"], "02.flac": after["02.flac"]}
	if got := e.trackRows(t); !maps.Equal(got, want) {
		t.Errorf("tracks after the failure = %+v, want %+v", got, want)
	}

	e.exec(t, `DROP TRIGGER fail_genre`)
	if err := e.sc.ScanAll(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if got := e.trackRows(t); !maps.Equal(got, after) {
		t.Errorf("tracks after the next scan = %+v, want %+v", got, after)
	}
}

// A trigger that rolls back the whole transaction takes the track's savepoint with it.
func TestScanStopsWhenFailedTrackCannotBeUndone(t *testing.T) {
	e := newEnv(t)
	e.sc.opts.Workers = 1
	e.makeTrackRow(t, "01.flac", trackRow{"One", "Artist A", "Album A", "Bad"})
	e.makeTrackRow(t, "02.flac", trackRow{"Two", "Artist B", "Album B", "Rock"})
	e.failGenre(t, "ROLLBACK")
	if err := e.sc.ScanAll(context.Background(), false); err == nil {
		t.Error("scan succeeded, want an error")
	}
	if n := e.count(t, "track"); n != 0 {
		t.Errorf("tracks = %d, want none", n)
	}
}
