package scanner

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/tallica/music-server/internal/artwork"
	"github.com/tallica/music-server/internal/events"
	"github.com/tallica/music-server/internal/store"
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
	args := []string{"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=44100:duration=0.3", "-ac", "2"}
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
			makeTrack(t, filepath.Join(e.dir, "Artist A", "Album One", fmt.Sprintf("CD%d", disc), fmt.Sprintf("%02d.flac", tr)), map[string]string{
				"title": fmt.Sprintf("Song %d-%d", disc, tr), "artist": "Artist A", "album": "Album One",
				"track": fmt.Sprint(tr), "date": "2001", "genre": "Rock",
			})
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
	ffmpeg(t, "-f", "lavfi", "-i", "color=c=0x2255aa:s=32x32", "-frames:v", "1", filepath.Join(e.dir, "Artist A", "Album One", "cover.png"))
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
	if err := e.db.R.QueryRow(`SELECT a.title FROM album a JOIN track t ON t.album_id = a.id WHERE t.title = 'untitled'`).Scan(&loose); err != nil {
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
	if err := e.db.R.QueryRow(`SELECT COUNT(*) FROM artist_fts WHERE artist_fts MATCH 'various'`).Scan(&hits); err != nil || hits != 1 {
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
	_ = e.db.R.QueryRow(`SELECT COUNT(*) FROM artist WHERE name IN ('Artist B', 'Artist C', 'Various Artists')`).Scan(&orphans)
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
