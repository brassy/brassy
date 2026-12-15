package scanner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
