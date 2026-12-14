package scanner

import (
	"archive/zip"
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// zipFiles packs files into an archive, stored uncompressed unless deflate is set.
func zipFiles(t *testing.T, archive string, files map[string]string, deflate bool) {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, src := range files {
		data, err := os.ReadFile(src)
		if err != nil {
			t.Fatal(err)
		}
		method := zip.Store
		if deflate {
			method = zip.Deflate
		}
		e, err := w.CreateHeader(&zip.FileHeader{Name: name, Method: method})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(archive, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writePNG(t *testing.T, path string) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for x := 0; x < 64; x++ {
		for y := 0; y < 64; y++ {
			img.Set(x, y, color.RGBA{200, 40, 40, 255})
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func TestScanZip(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	src := t.TempDir()
	tags := func(title, n string) map[string]string {
		return map[string]string{"title": title, "artist": "Zipper", "album": "Packed", "track": n}
	}
	makeTrack(t, filepath.Join(src, "1.flac"), tags("One", "1"))
	makeTrack(t, filepath.Join(src, "2.flac"), tags("Two", "2"))
	writePNG(t, filepath.Join(src, "cover.png"))

	archive := filepath.Join(e.dir, "Zipper - Packed.zip")
	zipFiles(t, archive, map[string]string{
		"Zipper - Packed - 01 One.flac": filepath.Join(src, "1.flac"),
		"Zipper - Packed - 02 Two.flac": filepath.Join(src, "2.flac"),
		"cover.png":                     filepath.Join(src, "cover.png"),
		"__MACOSX/._cover.png":          filepath.Join(src, "cover.png"),
	}, false)
	// A compressed archive cannot be played in place.
	zipFiles(t, filepath.Join(e.dir, "Squashed.zip"), map[string]string{"1.flac": filepath.Join(src, "1.flac")}, true)
	// An archive that was extracted next to itself is only scanned as the folder.
	makeTrack(t, filepath.Join(e.dir, "Extracted", "1.flac"), map[string]string{"title": "Loose", "album": "Extracted"})
	zipFiles(t, filepath.Join(e.dir, "Extracted.zip"), map[string]string{"1.flac": filepath.Join(src, "1.flac")}, false)

	before, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	beforeStat, _ := os.Stat(archive)
	if err := e.sc.ScanAll(ctx, false); err != nil {
		t.Fatal(err)
	}
	// Scanning only reads the archive.
	after, _ := os.ReadFile(archive)
	afterStat, _ := os.Stat(archive)
	if !bytes.Equal(before, after) || !afterStat.ModTime().Equal(beforeStat.ModTime()) ||
		afterStat.Mode() != beforeStat.Mode() {
		t.Error("scanning changed the archive")
	}
	if n := e.count(t, "track"); n != 3 {
		t.Fatalf("tracks = %d, want 3 (two from the archive, one from the extracted folder)", n)
	}
	var relDir, path string
	var art *int64
	if err := e.db.R.QueryRow(`SELECT t.rel_dir, t.path, a.artwork_id FROM track t JOIN album a ON a.id = t.album_id
		WHERE t.title = 'One'`).Scan(&relDir, &path, &art); err != nil {
		t.Fatal(err)
	}
	if relDir != "Zipper - Packed.zip" || path != filepath.Join(archive, "Zipper - Packed - 01 One.flac") ||
		art == nil {
		t.Errorf("zip track: rel_dir=%q path=%q art=%v", relDir, path, art)
	}
	errs := e.sc.Status().Errors
	if len(errs) != 1 || filepath.Base(filepath.Dir(errs[0].Path)) != "Squashed.zip" {
		t.Errorf("scan errors: %+v", errs)
	}

	// Nothing changed: the archive is not read again.
	tracks := e.count(t, "track")
	if err := e.sc.ScanAll(ctx, false); err != nil {
		t.Fatal(err)
	}
	if e.count(t, "track") != tracks {
		t.Error("rescan changed the track count")
	}

	// A new version of the archive with one track drops the other.
	zipFiles(t, archive, map[string]string{"Zipper - Packed - 01 One.flac": filepath.Join(src, "1.flac")}, false)
	// Make sure the archive's time differs from the first version's.
	later := time.Now().Add(10 * time.Second)
	if err := os.Chtimes(archive, later, later); err != nil {
		t.Fatal(err)
	}
	if err := e.sc.ScanAll(ctx, false); err != nil {
		t.Fatal(err)
	}
	if n := e.count(t, "track"); n != 2 {
		t.Errorf("after shrinking the archive: %d tracks, want 2", n)
	}

	// Removing the archive removes its tracks.
	if err := os.Remove(archive); err != nil {
		t.Fatal(err)
	}
	if err := e.sc.ScanAll(ctx, false); err != nil {
		t.Fatal(err)
	}
	if n := e.count(t, "track"); n != 1 {
		t.Errorf("after removing the archive: %d tracks, want 1", n)
	}
}

// An archive that can't be read keeps its tracks, as an unreadable folder does: the
// archive is most likely still there, so its tracks are not taken as deleted.
func TestUnreadableZipKeepsTracks(t *testing.T) {
	for _, c := range []string{"permissions", "damaged"} {
		t.Run(c, func(t *testing.T) {
			if c == "permissions" && (runtime.GOOS == "windows" || os.Geteuid() == 0) {
				t.Skip("needs permissions to be enforced")
			}
			e := newEnv(t)
			ctx := context.Background()
			src := t.TempDir()
			makeTrack(t, filepath.Join(src, "1.flac"), map[string]string{"title": "One", "album": "Packed"})
			makeTrack(t, filepath.Join(src, "2.flac"), map[string]string{"title": "Two", "album": "Packed"})
			archive := filepath.Join(e.dir, "Packed.zip")
			zipFiles(
				t,
				archive,
				map[string]string{"01.flac": filepath.Join(src, "1.flac"), "02.flac": filepath.Join(src, "2.flac")},
				false,
			)
			// A sibling archive whose name starts the same is still pruned when really gone.
			sibling := filepath.Join(e.dir, "Packed.zip2.zip")
			zipFiles(t, sibling, map[string]string{"01.flac": filepath.Join(src, "1.flac")}, false)
			if err := e.sc.ScanAll(ctx, false); err != nil {
				t.Fatal(err)
			}
			if n := e.count(t, "track"); n != 3 {
				t.Fatalf("tracks = %d, want 3", n)
			}
			if _, err := e.db.W.Exec(`INSERT INTO track_stats(track_id, play_count, starred_at)
				SELECT id, 2, 1 FROM track WHERE title = 'One' AND rel_dir = 'Packed.zip'`); err != nil {
				t.Fatal(err)
			}

			good, err := os.ReadFile(archive)
			if err != nil {
				t.Fatal(err)
			}
			switch c {
			case "permissions":
				if err := os.Chmod(archive, 0); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(archive, 0o644) })
			case "damaged":
				// A partly copied archive: the central directory at the end is missing.
				if err := os.WriteFile(archive, good[:len(good)/2], 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Remove(sibling); err != nil {
				t.Fatal(err)
			}
			if err := e.sc.ScanAll(ctx, false); err != nil {
				t.Fatal(err)
			}
			if n := e.count(t, "track"); n != 2 {
				t.Errorf("tracks = %d, want 2 (the archive's kept, the sibling's pruned)", n)
			}
			if n := e.count(t, "track_stats WHERE starred_at IS NOT NULL AND play_count = 2"); n != 1 {
				t.Errorf("starred = %d, want 1", n)
			}
			if st := e.sc.Status(); len(st.Errors) != 1 || st.Errors[0].Path != archive || st.Removed != 1 {
				t.Errorf("status = %+v, want one error for the archive and one removed track", st)
			}

			// Readable again: the same tracks, nothing added or removed.
			if c == "permissions" {
				if err := os.Chmod(archive, 0o644); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(archive, good, 0o644); err != nil {
				t.Fatal(err)
			}
			if err := e.sc.ScanAll(ctx, false); err != nil {
				t.Fatal(err)
			}
			if st := e.sc.Status(); st.Added+st.Removed != 0 || len(st.Errors) != 0 {
				t.Errorf("status after restore = %+v", st)
			}
			if n := e.count(t, "track_stats WHERE starred_at IS NOT NULL"); n != 1 {
				t.Errorf("starred after restore = %d, want 1", n)
			}
		})
	}
}
