package scanner

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/brassy/brassy/internal/artwork"
	"github.com/brassy/brassy/internal/library"
	"github.com/brassy/brassy/internal/scanner/meta"
	"github.com/brassy/brassy/internal/store"
)

// VariousArtists is the album artist used for compilations without one.
const VariousArtists = "Various Artists"

var discDirRe = library.DiscFolder

// writer is the single goroutine that writes scan results to the database.
type writer struct {
	s            *Scanner
	root         Root
	libraryEmpty bool
	now          int64

	tx      *sql.Tx
	pending int
	changed bool

	artists       map[string]int64 // library.NameKey(name) -> id
	genres        map[string]int64 // library.NameKey(name) -> id
	albums        map[string]int64 // group_key -> id
	artworks      map[string]int64 // hash -> id
	albumArtists  map[int64]bool   // albums whose artist links were refreshed in this scan
	touchedAlbums map[int64]bool
}

func newWriter(s *Scanner, root Root, libraryEmpty bool) *writer {
	w := &writer{
		s: s, root: root, libraryEmpty: libraryEmpty, now: time.Now().Unix(),
		touchedAlbums: map[int64]bool{},
	}
	w.resetCaches()
	return w
}

func (w *writer) resetCaches() {
	w.artists = map[string]int64{}
	w.genres = map[string]int64{}
	w.albums = map[string]int64{}
	w.artworks = map[string]int64{}
	w.albumArtists = map[int64]bool{}
}

func (w *writer) begin(ctx context.Context) error {
	if w.tx != nil {
		return nil
	}
	tx, err := w.s.db.W.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	w.tx = tx
	return nil
}

func (w *writer) commit() error {
	if w.tx == nil {
		return nil
	}
	err := w.tx.Commit()
	w.tx = nil
	w.pending = 0
	return err
}

func (w *writer) rollback() {
	if w.tx != nil {
		_ = w.tx.Rollback()
		w.tx = nil
	}
}

// consume writes parsed files in batches until results is closed.
func (w *writer) consume(ctx context.Context, results <-chan parsed) error {
	var firstErr error
	for res := range results {
		if firstErr != nil {
			continue // drain
		}
		if res.err != nil {
			w.s.addError(res.path, res.err)
			continue
		}
		if err := w.begin(ctx); err != nil {
			firstErr = err
			continue
		}
		if saved, err := w.saveTrack(ctx, res); err != nil {
			firstErr = err
			continue
		} else if !saved {
			continue
		}
		w.changed = true
		if res.update {
			w.s.updateStatus(func(st *Status) { st.Updated++ }, false)
		} else {
			w.s.updateStatus(func(st *Status) { st.Added++ }, false)
		}
		w.pending++
		if w.pending >= batchSize {
			if err := w.commit(); err != nil {
				firstErr = err
			}
		}
	}
	if firstErr != nil {
		w.rollback()
		return firstErr
	}
	return w.commit()
}

// saveTrack writes one track in a savepoint. A track that can't be written is undone and
// listed as a scan error; an error is returned only when the transaction can't go on.
func (w *writer) saveTrack(ctx context.Context, p parsed) (saved bool, err error) {
	if _, err := w.tx.ExecContext(ctx, `SAVEPOINT save_track`); err != nil {
		return false, err
	}
	writeErr := w.writeTrack(ctx, p)
	if writeErr == nil {
		_, err := w.tx.ExecContext(ctx, `RELEASE save_track`)
		return err == nil, err
	}
	w.s.addError(p.path, writeErr)
	if _, err := w.tx.ExecContext(ctx, `ROLLBACK TO save_track; RELEASE save_track`); err != nil {
		return false, fmt.Errorf("undo %s: %w", p.path, err)
	}
	// SQLite can give the IDs of undone rows to other rows.
	w.resetCaches()
	return false, nil
}

// finish deletes missing tracks, recomputes album aggregates, garbage-collects
// orphans and refreshes the search index.
func (w *writer) finish(ctx context.Context, missing []int64) error {
	if len(missing) == 0 && !w.changed {
		return nil
	}
	err := w.s.db.InTx(ctx, func(tx *sql.Tx) error {
		for _, id := range missing {
			var albumID sql.NullInt64
			if err := tx.QueryRowContext(ctx, `SELECT album_id FROM track WHERE id = ?`, id).
				Scan(&albumID); err != nil {
				return err
			}
			if albumID.Valid {
				w.touchedAlbums[albumID.Int64] = true
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM track_fts WHERE rowid = ?`, id); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM track WHERE id = ?`, id); err != nil {
				return err
			}
		}
		return finalize(ctx, tx, w.touchedAlbums)
	})
	if err != nil {
		return err
	}
	if len(missing) > 0 {
		w.changed = true
		w.s.updateStatus(func(st *Status) { st.Removed += len(missing) }, false)
	}
	return nil
}

// finalize recomputes aggregates for touched albums (all albums when nil), removes
// orphans, rebuilds the album and artist search indexes, bumps the update id and moves
// the library's change time on.
func finalize(ctx context.Context, tx *sql.Tx, touched map[int64]bool) error {
	var ids []int64
	if touched == nil {
		rows, err := tx.QueryContext(ctx, `SELECT id FROM album`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	} else {
		for id := range touched {
			ids = append(ids, id)
		}
	}
	for _, id := range ids {
		if err := updateAlbumAggregates(ctx, tx, id); err != nil {
			return fmt.Errorf("album %d aggregates: %w", id, err)
		}
	}
	gc := []string{
		`DELETE FROM album WHERE NOT EXISTS (SELECT 1 FROM track WHERE track.album_id = album.id)`,
		`DELETE FROM artist WHERE NOT EXISTS (SELECT 1 FROM track_artist WHERE artist_id = artist.id)
			AND NOT EXISTS (SELECT 1 FROM album_artist WHERE artist_id = artist.id)`,
		`DELETE FROM genre WHERE NOT EXISTS (SELECT 1 FROM track_genre WHERE genre_id = genre.id)`,
		`DELETE FROM artwork WHERE NOT EXISTS (SELECT 1 FROM track WHERE artwork_id = artwork.id)
			AND NOT EXISTS (SELECT 1 FROM album WHERE artwork_id = artwork.id)`,
		`INSERT INTO album_fts(album_fts) VALUES('delete-all')`,
		`INSERT INTO album_fts(rowid, title, album_artist) SELECT id, title, album_artist FROM album`,
		`INSERT INTO artist_fts(artist_fts) VALUES('delete-all')`,
		`INSERT INTO artist_fts(rowid, name) SELECT id, name FROM artist`,
	}
	for _, q := range gc {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("%s: %w", strings.Fields(q)[0], err)
		}
	}
	if _, err := store.BumpSystemUpdateID(ctx, tx); err != nil {
		return err
	}
	return touchLibraryChanged(ctx, tx)
}

// touchLibraryChanged sets kv.library_changed_at to now, or to one second past the
// library's last-modified time (the newest track change or the previous value) when that is
// not earlier. The last-modified time then moves on with every change, even when tracks are
// deleted or a folder is switched within the same second.
func touchLibraryChanged(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO kv(key, value) SELECT ?, MAX(?,
			IFNULL((SELECT MAX(updated_at) FROM track), 0) + 1,
			IFNULL((SELECT CAST(value AS INTEGER) FROM kv WHERE key = ?), 0) + 1) WHERE true
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		store.KeyLibraryChangedAt, time.Now().Unix(), store.KeyLibraryChangedAt)
	return err
}

// updateAlbumAggregates counts only listed tracks, so an album that spans an enabled and a
// switched-off music folder, or that is stored in several formats, shows the count, length and
// artwork of the tracks clients can see. It marks the copies first.
func updateAlbumAggregates(ctx context.Context, tx *sql.Tx, id int64) error {
	if err := markCopies(ctx, tx, id); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT codec, IFNULL(bit_depth, 0), IFNULL(sample_rate, 0),
		IFNULL(bitrate, 0), lossless FROM listed_track WHERE album_id = ?`, id)
	if err != nil {
		return err
	}
	var best formatInfo
	for rows.Next() {
		var f formatInfo
		if err := rows.Scan(&f.codec, &f.bitDepth, &f.sampleRate, &f.bitrate, &f.lossless); err != nil {
			rows.Close()
			return err
		}
		if f.better(best) {
			best = f
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE album SET
		track_count = (SELECT COUNT(*) FROM listed_track WHERE album_id = album.id),
		disc_count  = (SELECT MAX(1, IFNULL(MAX(disc_no), 1)) FROM listed_track WHERE album_id = album.id),
		duration_ms = (SELECT IFNULL(SUM(duration_ms), 0) FROM listed_track WHERE album_id = album.id),
		added_at    = IFNULL((SELECT MIN(added_at) FROM listed_track WHERE album_id = album.id), added_at),
		year        = (SELECT MIN(year) FROM listed_track WHERE album_id = album.id AND year > 0),
		artwork_id  = (SELECT artwork_id FROM listed_track WHERE album_id = album.id AND artwork_id IS NOT NULL
		               ORDER BY IFNULL(disc_no, 1), IFNULL(track_no, 0) LIMIT 1),
		best_format = ?
		WHERE id = ?`, best.String(), id)
	return err
}

type formatInfo struct {
	codec      string
	bitDepth   int
	sampleRate int
	bitrate    int
	lossless   bool
}

func (f formatInfo) better(o formatInfo) bool {
	if o.codec == "" {
		return true
	}
	if f.lossless != o.lossless {
		return f.lossless
	}
	if f.lossless {
		return f.bitDepth*f.sampleRate > o.bitDepth*o.sampleRate
	}
	return f.bitrate > o.bitrate
}

// String renders a badge such as "FLAC 24/96" or "MP3 320".
func (f formatInfo) String() string {
	if f.codec == "" {
		return ""
	}
	name := strings.ToUpper(f.codec)
	if f.lossless && f.bitDepth > 0 && f.sampleRate > 0 {
		return fmt.Sprintf("%s %d/%s", name, f.bitDepth, khz(f.sampleRate))
	}
	if f.bitrate > 0 {
		return fmt.Sprintf("%s %d", name, f.bitrate)
	}
	return name
}

func khz(rate int) string {
	if rate%1000 == 0 {
		return strconv.Itoa(rate / 1000)
	}
	return strconv.FormatFloat(float64(rate)/1000, 'f', 1, 64)
}

// trackNames are the names a track is stored under, after fallbacks for missing tags.
type trackNames struct {
	title, artistDisplay, albumArtistDisplay, albumTitle, groupKey string
	artists, albumArtists                                          []string
	discNo                                                         int
}

// writeTrack upserts one track and its album, artists, genres and artwork.
func (w *writer) writeTrack(ctx context.Context, p parsed) error {
	tx := w.tx
	info := p.info
	n := w.trackNames(p)
	title, artistDisplay, albumTitle := n.title, n.artistDisplay, n.albumTitle
	artworkID, err := w.artworkID(ctx, p)
	if err != nil {
		return err
	}
	albumID, err := w.album(ctx, n.groupKey, albumTitle, n.albumArtistDisplay, n.albumArtists, info)
	if err != nil {
		return fmt.Errorf("album: %w", err)
	}
	w.touchedAlbums[albumID] = true

	addedAt := w.now
	if w.libraryEmpty && p.mtime > 0 && p.mtime < w.now {
		addedAt = p.mtime
	}
	var trackID int64
	var prevAlbum sql.NullInt64
	if p.update {
		_ = tx.QueryRowContext(ctx, `SELECT album_id FROM track WHERE path = ?`, p.path).Scan(&prevAlbum)
		if prevAlbum.Valid {
			w.touchedAlbums[prevAlbum.Int64] = true
		}
	}
	err = tx.QueryRowContext(ctx, `INSERT INTO track(root_id, path, rel_dir, size, mtime, album_id, title, artist,
		track_no, disc_no, year, duration_ms, codec, container, mime, sample_rate, bit_depth, channels, bitrate,
		lossless, rg_track_gain, rg_track_peak, rg_album_gain, rg_album_peak, mbid, artwork_id, lyrics,
		added_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(path) DO UPDATE SET root_id=excluded.root_id, rel_dir=excluded.rel_dir, size=excluded.size,
		mtime=excluded.mtime, album_id=excluded.album_id, title=excluded.title, artist=excluded.artist,
		track_no=excluded.track_no, disc_no=excluded.disc_no, year=excluded.year, duration_ms=excluded.duration_ms,
		codec=excluded.codec, container=excluded.container, mime=excluded.mime, sample_rate=excluded.sample_rate,
		bit_depth=excluded.bit_depth, channels=excluded.channels, bitrate=excluded.bitrate,
		lossless=excluded.lossless, rg_track_gain=excluded.rg_track_gain, rg_track_peak=excluded.rg_track_peak,
		rg_album_gain=excluded.rg_album_gain, rg_album_peak=excluded.rg_album_peak, mbid=excluded.mbid,
		artwork_id=excluded.artwork_id, lyrics=excluded.lyrics, updated_at=excluded.updated_at
		RETURNING id`,
		w.root.ID, p.path, p.relDir, p.size, p.mtime, albumID, title, artistDisplay,
		nullInt(info.TrackNo), nullInt(n.discNo), nullInt(info.Year), info.Duration.Milliseconds(),
		info.Codec, info.Container, info.MIME, nullInt(info.SampleRate), nullInt(info.BitDepth),
		nullInt(info.Channels), nullInt(info.Bitrate), info.Lossless,
		info.RGTrackGain, info.RGTrackPeak, info.RGAlbumGain, info.RGAlbumPeak, nullStr(info.MBTrackID),
		artworkID, nullStr(info.Lyrics), addedAt, w.now,
	).Scan(&trackID)
	if err != nil {
		return err
	}

	if err := w.linkTrack(ctx, trackID, n.artists, info); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM track_fts WHERE rowid = ?`, trackID); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO track_fts(rowid, title, artist, album) VALUES (?, ?, ?, ?)`,
		trackID, title, artistDisplay, albumTitle)
	return err
}

// trackNames takes names from the tags, or from file and folder names where tags are missing.
func (w *writer) trackNames(p parsed) trackNames {
	info := p.info
	base := filepath.Base(p.path)
	n := trackNames{title: info.Title, discNo: info.DiscNo, albumTitle: info.Album}
	if n.title == "" {
		n.title = strings.TrimSuffix(base, filepath.Ext(base))
	}
	n.artists = w.splitArtists(info.Artists)
	n.artistDisplay = strings.Join(info.Artists, ", ")
	if n.artistDisplay == "" {
		n.artistDisplay = "Unknown Artist"
		n.artists = []string{"Unknown Artist"}
	}
	n.albumArtists = w.splitArtists(info.AlbumArtists)
	if len(n.albumArtists) == 0 {
		if info.Compilation {
			n.albumArtists = []string{VariousArtists}
		} else {
			n.albumArtists = n.artists
		}
	}
	n.albumArtistDisplay = strings.Join(info.AlbumArtists, ", ")
	if n.albumArtistDisplay == "" {
		n.albumArtistDisplay = strings.Join(n.albumArtists, ", ")
	}
	if n.discNo == 0 {
		if m := discDirRe.FindStringSubmatch(filepath.Base(filepath.Dir(p.path))); m != nil {
			n.discNo, _ = strconv.Atoi(m[2])
		}
	}
	n.groupKey = GroupKey(
		info.MBAlbumID,
		n.albumArtistDisplay,
		n.albumTitle,
		info.Compilation,
		p.relDir,
		w.s.opts.SplitAlbumsByFolder,
	)
	if n.albumTitle == "" {
		// Untagged files: one album per folder, named after it.
		dir := p.relDir
		if discDirRe.MatchString(filepath.Base(dir)) {
			dir = filepath.Dir(dir)
		}
		n.albumTitle = filepath.Base(dir)
		if n.albumTitle == "." || n.albumTitle == "" {
			n.albumTitle = w.root.Name
		}
		n.groupKey = fmt.Sprintf("dir:%d/%s", w.root.ID, dir)
	}
	return n
}

// artworkID stores the track's image once per scan and returns its ID, or nil without one.
func (w *writer) artworkID(ctx context.Context, p parsed) (any, error) {
	if p.art == nil {
		return nil, nil
	}
	if id, ok := w.artworks[p.art.Hash]; ok {
		return id, nil
	}
	id, err := artwork.Upsert(ctx, w.tx, p.art, p.artSource, p.artPath)
	if err != nil {
		return nil, fmt.Errorf("artwork: %w", err)
	}
	w.artworks[p.art.Hash] = id
	return id, nil
}

// linkTrack replaces a track's artist, composer, conductor and genre links.
func (w *writer) linkTrack(ctx context.Context, trackID int64, artists []string, info *meta.Info) error {
	tx := w.tx
	if _, err := tx.ExecContext(ctx, `DELETE FROM track_artist WHERE track_id = ?`, trackID); err != nil {
		return err
	}
	type link struct {
		names []string
		role  string
	}
	for _, l := range []link{{artists, "artist"}, {w.splitArtists(info.Composers), "composer"}, {w.splitArtists(info.Conductors), "conductor"}} {
		for pos, name := range l.names {
			aid, err := w.artist(ctx, name)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO track_artist(track_id, artist_id, role, position)
				VALUES (?, ?, ?, ?)`, trackID, aid, l.role, pos); err != nil {
				return err
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM track_genre WHERE track_id = ?`, trackID); err != nil {
		return err
	}
	for _, g := range info.Genres {
		gid, err := w.genre(ctx, g)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(
			ctx,
			`INSERT OR IGNORE INTO track_genre(track_id, genre_id) VALUES (?, ?)`,
			trackID,
			gid,
		); err != nil {
			return err
		}
	}
	return nil
}

func (w *writer) album(
	ctx context.Context,
	key, title, artistDisplay string,
	artists []string,
	info *meta.Info,
) (int64, error) {
	if id, ok := w.albums[key]; ok {
		return id, nil
	}
	tx := w.tx
	var id int64
	err := tx.QueryRowContext(ctx, `INSERT INTO album(title, sort_title, album_artist, original_year, mbid,
		release_group_mbid, compilation, group_key, added_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(group_key) DO UPDATE SET title=excluded.title, sort_title=excluded.sort_title,
		album_artist=excluded.album_artist, original_year=excluded.original_year, mbid=excluded.mbid,
		release_group_mbid=excluded.release_group_mbid, compilation=excluded.compilation,
		updated_at=excluded.updated_at
		RETURNING id`,
		title, SortName(title), artistDisplay, nullInt(info.OriginalYear), nullStr(info.MBAlbumID),
		nullStr(info.MBReleaseGroupID), info.Compilation,
		key, w.now, w.now).Scan(&id)
	if err != nil {
		return 0, err
	}
	w.albums[key] = id
	if !w.albumArtists[id] {
		w.albumArtists[id] = true
		if _, err := tx.ExecContext(ctx, `DELETE FROM album_artist WHERE album_id = ?`, id); err != nil {
			return 0, err
		}
		for pos, name := range artists {
			aid, err := w.artist(ctx, name)
			if err != nil {
				return 0, err
			}
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO album_artist(album_id, artist_id, position)
				VALUES (?, ?, ?)`, id, aid, pos); err != nil {
				return 0, err
			}
		}
	}
	return id, nil
}

func (w *writer) artist(ctx context.Context, name string) (int64, error) {
	key := library.NameKey(name)
	if id, ok := w.artists[key]; ok {
		return id, nil
	}
	if _, err := w.tx.ExecContext(ctx, `INSERT INTO artist(name, sort_name, name_key) VALUES (?, ?, ?)
		ON CONFLICT DO NOTHING`, name, SortName(name), key); err != nil {
		return 0, err
	}
	var id int64
	err := w.tx.QueryRowContext(ctx, `SELECT id FROM artist WHERE name_key = ? AND mbid IS NULL`, key).Scan(&id)
	if err != nil {
		return 0, err
	}
	w.artists[key] = id
	return id, nil
}

func (w *writer) genre(ctx context.Context, name string) (int64, error) {
	key := library.NameKey(name)
	if id, ok := w.genres[key]; ok {
		return id, nil
	}
	// The second clause adopts a row whose name matches under NOCASE but whose key
	// predates the scanner's (see migration 00003).
	var id int64
	err := w.tx.QueryRowContext(ctx, `INSERT INTO genre(name, name_key) VALUES (?, ?)
		ON CONFLICT(name_key) DO UPDATE SET name = genre.name
		ON CONFLICT(name) DO UPDATE SET name_key = excluded.name_key
		RETURNING id`, name, key).Scan(&id)
	if err != nil {
		return 0, err
	}
	w.genres[key] = id
	return id, nil
}

func (w *writer) splitArtists(names []string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(n string) {
		n = strings.TrimSpace(n)
		if n != "" && !seen[library.NameKey(n)] {
			seen[library.NameKey(n)] = true
			out = append(out, n)
		}
	}
	for _, n := range names {
		parts := []string{n}
		for _, sep := range w.s.opts.ArtistSeparators {
			if sep == "" {
				continue
			}
			var next []string
			for _, p := range parts {
				next = append(next, strings.Split(p, sep)...)
			}
			parts = next
		}
		for _, p := range parts {
			add(p)
		}
	}
	return out
}

// GroupKey computes an album's identity (see docs/DATA_MODEL.md, "Album grouping").
func GroupKey(mbAlbumID, albumArtist, album string, compilation bool, relDir string, splitByFolder bool) string {
	if mbAlbumID != "" {
		return "mb:" + strings.ToLower(strings.TrimSpace(mbAlbumID))
	}
	artist := albumArtist
	if compilation && artist == "" {
		artist = VariousArtists
	}
	key := "tag:" + library.NameKey(artist) + "|" + library.NameKey(album)
	if splitByFolder {
		dir := relDir
		if discDirRe.MatchString(filepath.Base(dir)) {
			dir = filepath.Dir(dir)
		}
		key += "|" + dir
	}
	return key
}

// SortName moves a leading English article to the end: "The Band" -> "Band, The".
func SortName(s string) string {
	for _, a := range []string{"The ", "A ", "An "} {
		if len(s) > len(a) && strings.EqualFold(s[:len(a)], a) {
			return strings.TrimSpace(s[len(a):]) + ", " + strings.TrimSpace(s[:len(a)])
		}
	}
	return s
}

func nullInt(n int) any {
	if n == 0 {
		return nil
	}
	return n
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}
