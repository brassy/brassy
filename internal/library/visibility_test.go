package library

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/brassy/brassy/internal/store"
)

// newSplitLibrary returns a library over two music folders, /a (root 1) and /b (root 2):
//
//   - album 1 "Split" by artist 1 "Shared": track 1 in /a, track 2 in /b
//   - album 2 "Gone" by artist 2 "Hidden", from 1995: tracks 3 and 4 in /b
//   - album 3 "Here" by artist 3 "Plain": track 5 in /a
//
// Only hidden tracks have the "Rock" tag. Track 3 has a star, a rating and a play; album 2
// and artist 2 are starred; playlist 1 holds tracks 3 and 1.
func newSplitLibrary(t *testing.T) (*Service, *store.DB) {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.W.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO library_root(id, path, name) VALUES (1, '/a', 'A'), (2, '/b', 'B')`)
	exec(
		`INSERT INTO artwork(id, hash, source, mime) VALUES (7, 'h7', 'folder', 'image/jpeg'), (8, 'h8', 'folder', 'image/jpeg')`,
	)
	exec(`INSERT INTO artist(id, name, sort_name, name_key) VALUES
		(1, 'Shared', 'Shared', 'shared'), (2, 'Hidden', 'Hidden', 'hidden'), (3, 'Plain', 'Plain', 'plain')`)
	exec(`INSERT INTO album(id, title, sort_title, album_artist, year, group_key, artwork_id, track_count, duration_ms,
		added_at, updated_at) VALUES
		(1, 'Split', 'Split', 'Shared', 2001, 'k1', 7, 2, 120000, 1, 0),
		(2, 'Gone', 'Gone', 'Hidden', 1995, 'k2', 8, 2, 120000, 2, 0),
		(3, 'Here', 'Here', 'Plain', 2003, 'k3', NULL, 1, 60000, 3, 0)`)
	exec(`INSERT INTO album_artist(album_id, artist_id, position) VALUES (1, 1, 0), (2, 2, 0), (3, 3, 0)`)
	for _, tr := range []struct {
		id, root, album, artist int
		title                   string
	}{{1, 1, 1, 1, "Alpha"}, {2, 2, 1, 1, "Bravo"}, {3, 2, 2, 2, "Charlie"}, {4, 2, 2, 2, "Delta"}, {5, 1, 3, 3, "Echo"}} {
		root := map[int]string{1: "/a", 2: "/b"}[tr.root]
		exec(`INSERT INTO track(id, root_id, path, rel_dir, size, mtime, album_id, title, artist, track_no, duration_ms,
			codec, container, mime, lossless, artwork_id, added_at, updated_at)
			VALUES (?, ?, ?, 'Dir', 100, 0, ?, ?, 'x', ?, 60000, 'flac', 'flac', 'audio/flac', 1, ?, 0, 0)`,
			tr.id, tr.root, fmt.Sprintf("%s/Dir/%d.flac", root, tr.id), tr.album, tr.title, tr.id,
			map[int]any{1: 7, 2: 8, 3: nil}[tr.album])
		exec(
			`INSERT INTO track_artist(track_id, artist_id, role, position) VALUES (?, ?, 'artist', 0)`,
			tr.id,
			tr.artist,
		)
		exec(`INSERT INTO track_fts(rowid, title, artist, album) VALUES (?, ?, 'x', '')`, tr.id, tr.title)
	}
	for _, a := range []struct {
		id    int
		title string
	}{{1, "Split"}, {2, "Gone"}, {3, "Here"}} {
		exec(`INSERT INTO album_fts(rowid, title, album_artist) VALUES (?, ?, '')`, a.id, a.title)
	}
	exec(`INSERT INTO artist_fts(rowid, name) VALUES (1, 'Shared'), (2, 'Hidden'), (3, 'Plain')`)
	exec(`INSERT INTO genre(id, name, name_key) VALUES (1, 'Rock', 'rock'), (2, 'Jazz', 'jazz')`)
	exec(`INSERT INTO track_genre(track_id, genre_id) VALUES (3, 1), (2, 1), (1, 2)`)
	// Hidden track 2 adds a guest artist, a genre and a hi-res format to the visible album 1.
	exec(`INSERT INTO track_artist(track_id, artist_id, role, position) VALUES (2, 2, 'artist', 1)`)
	exec(`UPDATE track SET bit_depth = 24, sample_rate = 96000 WHERE id = 2`)
	exec(`INSERT INTO track_stats(track_id, play_count, last_played, starred_at, rating) VALUES (3, 1, 100, 50, 4)`)
	exec(`INSERT INTO play_history(track_id, played_at) VALUES (3, 100)`)
	exec(`INSERT INTO album_stats(album_id, starred_at) VALUES (2, 60)`)
	exec(`INSERT INTO artist_stats(artist_id, starred_at) VALUES (2, 70)`)
	exec(`INSERT INTO playlist(id, name, created_at, updated_at) VALUES (1, 'Mix', 0, 0)`)
	exec(`INSERT INTO playlist_item(playlist_id, position, track_id) VALUES (1, 0, 3), (1, 1, 1)`)
	return New(db), db
}

func albumIDs(as []AlbumSummary) []int64 {
	ids := make([]int64, 0, len(as))
	for _, a := range as {
		ids = append(ids, a.ID)
	}
	return ids
}

func artistIDs(as []ArtistSummary) []int64 {
	ids := make([]int64, 0, len(as))
	for _, a := range as {
		ids = append(ids, a.ID)
	}
	return ids
}

func ids(ts []Track) []int64 {
	out := make([]int64, 0, len(ts))
	for _, t := range ts {
		out = append(out, t.ID)
	}
	return out
}

func TestSwitchedOffRootIsHidden(t *testing.T) {
	ctx := context.Background()
	lib, db := newSplitLibrary(t)
	// The newest scan wrote a track of the folder that is switched off.
	if _, err := db.W.Exec(`UPDATE track SET updated_at = 500 WHERE id = 3`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.W.Exec(`UPDATE library_root SET enabled = 0 WHERE id = 2`); err != nil {
		t.Fatal(err)
	}
	want := func(what string, got, want []int64) {
		t.Helper()
		if !slices.Equal(got, want) {
			t.Errorf("%s = %v, want %v", what, got, want)
		}
	}
	notFound := func(what string, err error) {
		t.Helper()
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: err = %v, want ErrNotFound", what, err)
		}
	}

	albums, err := lib.Albums(ctx, AlbumFilter{})
	if err != nil {
		t.Fatal(err)
	}
	want("albums", albumIDs(albums.Items), []int64{3, 1})
	if albums.Total != 2 {
		t.Errorf("albums total = %d", albums.Total)
	}
	for _, f := range []AlbumFilter{{ArtistID: 2}, {GenreID: 1}, {Format: "hires"}, {Decade: 1990}} {
		p, err := lib.Albums(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		want(fmt.Sprintf("albums %+v", f), albumIDs(p.Items), []int64{})
	}
	_, err = lib.Album(ctx, 2)
	notFound("album 2", err)
	a, err := lib.Album(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Discs) != 1 || len(a.Discs[0].Tracks) != 1 || a.FileCount != 1 || len(a.Folders) != 1 ||
		a.Folders[0].RootID != 1 {
		t.Errorf("album 1 = %+v", a)
	}
	if len(a.Genres) != 1 || a.Genres[0].Name != "Jazz" {
		t.Errorf("album 1 genres = %+v", a.Genres)
	}
	recent, err := lib.RecentlyAdded(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	want("recently added", albumIDs(recent), []int64{3, 1})

	artists, err := lib.Artists(ctx, ArtistFilter{})
	if err != nil {
		t.Fatal(err)
	}
	want("album artists", artistIDs(artists.Items), []int64{3, 1})
	if artists.Total != 2 {
		t.Errorf("artists total = %d", artists.Total)
	}
	trackArtists, err := lib.Artists(ctx, ArtistFilter{Role: "artist"})
	if err != nil {
		t.Fatal(err)
	}
	want("track artists", artistIDs(trackArtists.Items), []int64{3, 1})
	_, err = lib.Artist(ctx, 2)
	notFound("artist 2", err)
	shared, err := lib.Artist(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if shared.TrackCount != 1 || shared.AlbumCount != 1 {
		t.Errorf("artist 1 counts = %d tracks, %d albums", shared.TrackCount, shared.AlbumCount)
	}
	artistTracks, err := lib.ArtistTracks(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	want("artist 1 tracks", ids(artistTracks), []int64{1})

	_, err = lib.Track(ctx, 3)
	notFound("track 3", err)
	_, err = lib.TrackFile(ctx, 3)
	notFound("track file 3", err)
	tracks, err := lib.Tracks(ctx, []int64{1, 2, 3, 5})
	if err != nil {
		t.Fatal(err)
	}
	want("tracks", ids(tracks), []int64{1, 5})
	listed, err := lib.ListTracks(ctx, TrackFilter{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	want("listed tracks", ids(listed), []int64{5, 1})

	for _, q := range []string{"Gone", "Hidden", "Charlie", "Bravo"} {
		res, err := lib.Search(ctx, q, nil, 10)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Artists)+len(res.Albums)+len(res.Tracks) != 0 {
			t.Errorf("search %q = %+v", q, res)
		}
		res, err = lib.SearchWindows(ctx, q, Window{Limit: 10}, Window{Limit: 10}, Window{Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Artists)+len(res.Albums)+len(res.Tracks) != 0 {
			t.Errorf("search windows %q = %+v", q, res)
		}
	}
	all, err := lib.SearchWindows(ctx, "", Window{Limit: 10}, Window{Limit: 10}, Window{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	want("empty search artists", artistIDs(all.Artists), []int64{3, 1})
	want("empty search albums", albumIDs(all.Albums), []int64{3, 1})

	genres, err := lib.Genres(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(genres) != 1 || genres[0].Name != "Jazz" || genres[0].TrackCount != 1 {
		t.Errorf("genres = %+v", genres)
	}
	_, err = lib.Genre(ctx, 1)
	notFound("genre 1", err)
	_, err = lib.GenreByName(ctx, "Rock")
	notFound("genre Rock", err)
	decades, err := lib.Decades(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(decades) != 1 || decades[0].Year != 2000 {
		t.Errorf("decades = %+v", decades)
	}
	st, err := lib.Stats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.Tracks != 2 || st.Albums != 2 || st.Artists != 2 || st.Genres != 1 || st.DurationMS != 120000 ||
		st.SizeBytes != 200 ||
		st.LastScanAt != 500 {
		t.Errorf("stats = %+v", st)
	}

	played, err := lib.MostPlayedTracks(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	want("most played", ids(played), []int64{})
	recentlyPlayed, err := lib.RecentlyPlayed(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	want("recently played", albumIDs(recentlyPlayed), []int64{})
	for _, activity := range []string{"frequent", "recent", "starred", "highest"} {
		got, err := lib.AlbumsByActivity(ctx, activity, 10, 0)
		if err != nil {
			t.Fatal(err)
		}
		want("albums by "+activity, albumIDs(got), []int64{})
	}
	history, err := lib.History(ctx, 10, "")
	if err != nil {
		t.Fatal(err)
	}
	if history.Total != 0 || len(history.Items) != 0 {
		t.Errorf("history = %+v", history)
	}
	starred, err := lib.Starred(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(starred.Artists)+len(starred.Albums)+len(starred.Tracks) != 0 {
		t.Errorf("starred = %+v", starred)
	}
	td, err := lib.TrackDetails(ctx, []int64{3})
	if err != nil {
		t.Fatal(err)
	}
	ad, err := lib.AlbumDetails(ctx, []int64{1, 2})
	if err != nil {
		t.Fatal(err)
	}
	rd, err := lib.ArtistDetails(ctx, []int64{2})
	if err != nil {
		t.Fatal(err)
	}
	if len(td) != 0 || len(ad) != 1 || ad[1] == nil || len(ad[1].Genres) != 1 || len(rd) != 0 {
		t.Errorf("details: tracks %v, albums %v, artists %v", td, ad, rd)
	}

	notFound("star track 3", lib.SetStarred(ctx, KindTrack, []int64{3}, false))
	notFound("star album 2", lib.SetStarred(ctx, KindAlbum, []int64{2}, true))
	notFound("rate artist 2", lib.SetRating(ctx, KindArtist, 2, 1))
	if err := lib.RecordPlay(ctx, 3, "", time.Unix(200, 0)); err != nil {
		t.Fatal(err)
	}
	for _, k := range []struct {
		kind Kind
		id   int64
	}{{KindTrack, 2}, {KindAlbum, 2}, {KindArtist, 2}} {
		_, err := lib.ArtworkFor(ctx, k.kind, k.id)
		notFound(fmt.Sprintf("artwork for %s %d", k.kind, k.id), err)
	}

	root, err := lib.Folder(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(root.Folders) != 1 || root.Folders[0].Path != "1" {
		t.Errorf("folders = %+v", root.Folders)
	}
	_, err = lib.Folder(ctx, "2")
	notFound("folder 2", err)
	_, err = lib.Folder(ctx, "2/Dir")
	notFound("folder 2/Dir", err)
	folderTracks, err := lib.FolderTracks(ctx, "2")
	if err != nil {
		t.Fatal(err)
	}
	want("folder 2 tracks", ids(folderTracks), []int64{})

	p, err := lib.Playlist(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if trackIDs(p) != "1" || p.TrackCount != 1 || p.DurationMS != 60000 || p.Artwork == nil || p.Artwork.ID != 7 {
		t.Errorf("playlist = %+v", p)
	}

	// Switched back on, everything returns with its star, rating and play count; the
	// play recorded while it was hidden did not count.
	if _, err := db.W.Exec(`UPDATE library_root SET enabled = 1 WHERE id = 2`); err != nil {
		t.Fatal(err)
	}
	tr, err := lib.Track(ctx, 3)
	if err != nil {
		t.Fatal(err)
	}
	if tr.StarredAt != 50 || tr.Rating != 4 || tr.PlayCount != 1 {
		t.Errorf("track 3 = starred %d, rating %d, plays %d", tr.StarredAt, tr.Rating, tr.PlayCount)
	}
	starred, err = lib.Starred(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want("starred albums", albumIDs(starred.Albums), []int64{2})
	want("starred artists", artistIDs(starred.Artists), []int64{2})
	p, err = lib.Playlist(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if trackIDs(p) != "3 1" || p.TrackCount != 2 {
		t.Errorf("playlist after switching on = %+v", p)
	}
}

func TestLastScanAtFollowsRootSwitch(t *testing.T) {
	ctx := context.Background()
	lib, db := newSplitLibrary(t)
	if _, err := db.W.Exec(`UPDATE track SET updated_at = 500 WHERE id = 3`); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		changedAt string
		want      int64
	}{{"", 500}, {"400", 500}, {"900", 900}} {
		if c.changedAt != "" {
			if err := store.SetKV(ctx, db.W, store.KeyLibraryChangedAt, c.changedAt); err != nil {
				t.Fatal(err)
			}
		}
		st, err := lib.Stats(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if st.LastScanAt != c.want {
			t.Errorf("roots changed at %q: LastScanAt = %d, want %d", c.changedAt, st.LastScanAt, c.want)
		}
	}
}
