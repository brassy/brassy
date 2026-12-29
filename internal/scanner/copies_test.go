package scanner

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"github.com/rs/zerolog"

	"github.com/brassy/brassy/internal/artwork"
	"github.com/brassy/brassy/internal/events"
	"github.com/brassy/brassy/internal/library"
	"github.com/brassy/brassy/internal/store"
)

func TestCopyLevels(t *testing.T) {
	flac := formatInfo{codec: "flac", bitDepth: 24, sampleRate: 44100, lossless: true}
	alac := formatInfo{codec: "alac", bitDepth: 24, sampleRate: 44100, lossless: true}
	cd := formatInfo{codec: "flac", bitDepth: 16, sampleRate: 44100, lossless: true}
	lossy := func(codec string, bitrate int) formatInfo { return formatInfo{codec: codec, bitrate: bitrate} }
	track := func(id int64, root int64, dir string, no int, ms int64, f formatInfo) albumTrack {
		return albumTrack{
			id: id, duration: ms, disc: 1, no: no, title: fmt.Sprintf("Song %d", no),
			set: trackSet{root, dir, f.codec}, format: f,
		}
	}
	retitled := track(2, 1, "mp3", 1, 60000, lossy("mp3", 320))
	retitled.title = "Another"
	disc2 := track(2, 1, "CD2", 1, 60000, flac)
	disc2.disc = 2

	for name, c := range map[string]struct {
		tracks []albumTrack
		want   map[int64]int
	}{
		"four zips": {
			[]albumTrack{
				track(1, 1, "a.zip", 1, 644000, alac), track(2, 1, "b.zip", 1, 644900, lossy("aac", 170)),
				track(3, 1, "c.zip", 1, 644000, flac), track(4, 1, "d.zip", 1, 644000, lossy("vorbis", 192)),
			},
			map[int64]int{1: copyInRoot, 2: copyInRoot, 4: copyInRoot},
		},
		"formats in one folder": {
			[]albumTrack{track(1, 1, "x", 1, 60000, lossy("mp3", 320)), track(2, 1, "x", 1, 60000, flac)},
			map[int64]int{1: copyInRoot},
		},
		"the better one is in another music folder": {
			[]albumTrack{track(1, 1, "x", 1, 60000, flac), track(2, 2, "x", 1, 60000, lossy("mp3", 320))},
			map[int64]int{2: copyOfOtherRoot},
		},
		"higher resolution wins": {
			[]albumTrack{track(1, 1, "a", 1, 60000, cd), track(2, 1, "b", 1, 60000, alac)},
			map[int64]int{1: copyInRoot},
		},
		"lossy sets are ranked whole": {
			[]albumTrack{
				track(1, 1, "a", 1, 60000, lossy("aac", 200)), track(2, 1, "a", 2, 60000, lossy("aac", 100)),
				track(3, 1, "o", 1, 60000, lossy("vorbis", 192)), track(4, 1, "o", 2, 60000, lossy("vorbis", 192)),
			},
			map[int64]int{1: copyInRoot, 2: copyInRoot},
		},
		"a track only the worse set has stays": {
			[]albumTrack{
				track(1, 1, "a", 1, 60000, flac), track(2, 1, "b", 1, 60000, lossy("mp3", 320)),
				track(3, 1, "b", 2, 60000, lossy("mp3", 320)),
			},
			map[int64]int{2: copyInRoot},
		},
		"another title":  {[]albumTrack{track(1, 1, "flac", 1, 60000, flac), retitled}, map[int64]int{}},
		"another length": {[]albumTrack{track(1, 1, "a", 1, 60000, flac), track(2, 1, "b", 1, 90000, cd)}, map[int64]int{}},
		"another disc":   {[]albumTrack{track(1, 1, "CD1", 1, 60000, flac), disc2}, map[int64]int{}},
		"no track number": {
			[]albumTrack{track(1, 1, "a", 0, 60000, flac), track(2, 1, "b", 0, 60000, cd)},
			map[int64]int{},
		},
	} {
		got := copyLevels(c.tracks)
		for _, tr := range c.tracks {
			if got[tr.id] != c.want[tr.id] {
				t.Errorf("%s: track %d: level %d, want %d", name, tr.id, got[tr.id], c.want[tr.id])
			}
		}
	}
}

// TestAlbumInTwoFormats follows an album stored as FLAC in one music folder and MP3 in another.
func TestAlbumInTwoFormats(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := store.Open(ctx, filepath.Join(tmp, "t.db"))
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
	exec(`INSERT INTO library_root(id, path, name) VALUES (1, ?, 'A'), (2, ?, 'B')`,
		filepath.Join(tmp, "a"), filepath.Join(tmp, "b"))
	exec(`INSERT INTO album(id, title, sort_title, album_artist, group_key, added_at, updated_at)
		VALUES (1, 'Both', 'Both', 'X', 'k1', 0, 0)`)
	for id := 1; id <= 4; id++ { // 1 and 2 are FLAC in /a, 3 and 4 the same songs as MP3 in /b
		root, no, codec := (id+1)/2, (id-1)%2+1, "flac"
		if root == 2 {
			codec = "mp3"
		}
		exec(`INSERT INTO track(id, root_id, path, rel_dir, size, mtime, album_id, title, artist, track_no, duration_ms,
			codec, container, mime, sample_rate, bit_depth, bitrate, lossless, added_at, updated_at)
			VALUES (?, ?, ?, 'Both', 1, 0, 1, ?, 'X', ?, 60000, ?, ?, 'audio/x', 44100, 16, 320, ?, 1, 0)`,
			id, root, fmt.Sprintf("/%d/%d", root, id), fmt.Sprintf("Song %d", no), no, codec, codec, codec == "flac")
		exec(`INSERT INTO track_fts(rowid, title, artist, album) VALUES (?, 'Song', 'X', 'Both')`, id)
	}
	lib := library.New(db)
	check := func(what string, ctx context.Context, want ...int64) {
		t.Helper()
		a, err := lib.Album(ctx, 1)
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		var got []int64
		for _, d := range a.Discs {
			for _, tr := range d.Tracks {
				got = append(got, tr.ID)
			}
		}
		if !slices.Equal(got, want) || a.TrackCount != len(want) || a.DurationMS != int64(60000*len(want)) {
			t.Errorf("%s: tracks %v, count %d, %d ms; want %v", what, got, a.TrackCount, a.DurationMS, want)
		}
		res, err := lib.Search(ctx, "song", []string{"track"}, 10)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Tracks) != len(want) {
			t.Errorf("%s: search found %d tracks, want %d", what, len(res.Tracks), len(want))
		}
	}

	// What a migrated library has: no marks, and a pending refresh the first scan carries out,
	// though both folders are missing from the disk.
	exec(`INSERT INTO kv(key, value) VALUES (?, '1')`, store.KeyLibraryRefresh)
	sc := New(db, artwork.New(db, tmp, zerolog.Nop()), events.New(), zerolog.Nop(), Options{})
	_ = sc.ScanAll(ctx, false)
	check("both on", ctx, 1, 2)
	var pending int
	if err := db.R.QueryRow(`SELECT COUNT(*) FROM kv WHERE key = ?`, store.KeyLibraryRefresh).
		Scan(&pending); err != nil ||
		pending != 0 {
		t.Errorf("refresh still pending: %d, %v", pending, err)
	}
	check("only folder A", library.InFolder(ctx, 1), 1, 2)
	check("only folder B", library.InFolder(ctx, 2), 3, 4)

	// The copies can still be reached one by one and in their folder.
	if ts, err := lib.Tracks(ctx, []int64{3}); err != nil || len(ts) != 1 {
		t.Errorf("copy by id: %v, %v", ts, err)
	}
	if ts, err := lib.FolderTracks(ctx, "2"); err != nil || len(ts) != 2 {
		t.Errorf("copies in their folder: %v, %v", ts, err)
	}

	exec(`UPDATE library_root SET enabled = 0 WHERE id = 1`)
	if err := db.InTx(ctx, func(tx *sql.Tx) error { return finalize(ctx, tx, nil) }); err != nil {
		t.Fatal(err)
	}
	check("FLAC folder switched off", ctx, 3, 4)
}
