package library

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/brassy/brassy/internal/store"
)

// Service answers read queries against the library.
type Service struct {
	db *store.DB
}

// New returns a library service.
func New(db *store.DB) *Service { return &Service{db: db} }

// MaxLimit caps list sizes.
const MaxLimit = 500

func clampLimit(n, def int) int {
	if n <= 0 {
		return def
	}
	return min(n, MaxLimit)
}

// EncodeCursor and DecodeCursor turn an offset into an opaque cursor.
func EncodeCursor(offset int) string {
	return base64.RawURLEncoding.EncodeToString([]byte("o:" + strconv.Itoa(offset)))
}

var errCursor = fmt.Errorf("%w: bad cursor", ErrInvalid)

// DecodeCursor parses a cursor produced by EncodeCursor. An empty cursor is offset 0.
func DecodeCursor(c string) (int, error) {
	if c == "" {
		return 0, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil || !strings.HasPrefix(string(b), "o:") {
		return 0, errCursor
	}
	n, err := strconv.Atoi(string(b[2:]))
	if err != nil || n < 0 {
		return 0, errCursor
	}
	return n, nil
}

func nextCursor(offset, count, total int) *string {
	if offset+count >= total {
		return nil
	}
	c := EncodeCursor(offset + count)
	return &c
}

// ftsQuery turns user input into an FTS5 prefix query: every word must match a token prefix.
func ftsQuery(q string) string {
	words := strings.FieldsFunc(q, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
	parts := make([]string, 0, len(words))
	for _, w := range words {
		parts = append(parts, `"`+w+`"*`)
	}
	return strings.Join(parts, " ")
}

const albumCols = `a.id, a.title, a.album_artist, IFNULL(a.year, 0), a.compilation, a.track_count, a.disc_count,
	a.duration_ms, IFNULL(a.best_format, ''), a.added_at, a.artwork_id, IFNULL(w.color, ''), IFNULL(substr(w.hash, 1, 12), ''),
	IFNULL(ast.starred_at, 0), IFNULL(ast.rating, 0),
	EXISTS (SELECT 1 FROM visible_track t WHERE t.album_id = a.id AND (t.rel_dir LIKE '%.zip' OR t.rel_dir LIKE '%.zip/%'))`

const albumFrom = ` FROM visible_album a LEFT JOIN artwork w ON w.id = a.artwork_id
	LEFT JOIN album_stats ast ON ast.album_id = a.id`

func scanAlbum(sc interface{ Scan(...any) error }) (AlbumSummary, error) {
	var a AlbumSummary
	var artID sql.NullInt64
	var color, version string
	err := sc.Scan(&a.ID, &a.Title, &a.AlbumArtist, &a.Year, &a.Compilation, &a.TrackCount, &a.DiscCount,
		&a.DurationMS, &a.BestFormat, &a.AddedAt, &artID, &color, &version, &a.StarredAt, &a.Rating, &a.InArchive)
	if artID.Valid {
		a.Artwork = &Artwork{ID: artID.Int64, Color: color, Version: version}
	}
	return a, err
}

func (s *Service) queryAlbums(ctx context.Context, q string, args ...any) ([]AlbumSummary, error) {
	rows, err := s.query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AlbumSummary{}
	for rows.Next() {
		a, err := scanAlbum(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// AlbumFilter selects and orders albums.
type AlbumFilter struct {
	ArtistID int64
	GenreID  int64
	Year     int
	Decade   int    // e.g. 1990
	YearFrom int    // inclusive; 0 for no bound
	YearTo   int    // inclusive; 0 for no bound
	Format   string // "", "lossless", "hires"
	Query    string
	Sort     string // title | artist | year | added | random
	Order    string // asc | desc
	Seed     int64  // for random order; keeps pages consistent
	Limit    int
	Cursor   string
}

// Albums lists albums.
func (s *Service) Albums(ctx context.Context, f AlbumFilter) (Page[AlbumSummary], error) {
	offset, err := DecodeCursor(f.Cursor)
	if err != nil {
		return Page[AlbumSummary]{}, err
	}
	limit := clampLimit(f.Limit, 100)
	cond, args := albumWhere(f)
	var total int
	if err := s.queryRow(ctx, `SELECT COUNT(*) FROM visible_album a`+cond, args...).Scan(&total); err != nil {
		return Page[AlbumSummary]{}, err
	}
	items, err := s.queryAlbums(ctx, `SELECT `+albumCols+albumFrom+cond+` ORDER BY `+albumOrder(f)+` LIMIT ? OFFSET ?`,
		append(args, limit, offset)...)
	if err != nil {
		return Page[AlbumSummary]{}, err
	}
	return Page[AlbumSummary]{Items: items, Total: total, Next: nextCursor(offset, len(items), total)}, nil
}

// albumWhere returns f's WHERE clause (empty, or with a leading space) and its arguments.
func albumWhere(f AlbumFilter) (string, []any) {
	var where []string
	var args []any
	add := func(cond string, a ...any) {
		where = append(where, cond)
		args = append(args, a...)
	}
	if f.ArtistID > 0 {
		add(`(a.id IN (SELECT album_id FROM album_artist WHERE artist_id = ?)
			OR a.id IN (SELECT t.album_id FROM visible_track t JOIN track_artist ta ON ta.track_id = t.id WHERE ta.artist_id = ?))`,
			f.ArtistID, f.ArtistID)
	}
	if f.GenreID > 0 {
		add(
			`a.id IN (SELECT t.album_id FROM visible_track t JOIN track_genre tg ON tg.track_id = t.id WHERE tg.genre_id = ?)`,
			f.GenreID,
		)
	}
	if f.Year > 0 {
		add(`a.year = ?`, f.Year)
	}
	if f.YearFrom > 0 {
		add(`a.year >= ?`, f.YearFrom)
	}
	if f.YearTo > 0 {
		add(`a.year <= ?`, f.YearTo)
	}
	if f.Decade > 0 {
		add(`a.year >= ? AND a.year < ?`, f.Decade, f.Decade+10)
	}
	switch f.Format {
	case "lossless":
		add(`EXISTS (SELECT 1 FROM visible_track t WHERE t.album_id = a.id AND t.lossless = 1)`)
	case "hires":
		add(`EXISTS (SELECT 1 FROM visible_track t WHERE t.album_id = a.id AND t.lossless = 1
			AND (t.bit_depth > 16 OR t.sample_rate > 48000))`)
	}
	if fq := ftsQuery(f.Query); fq != "" {
		add(`a.id IN (SELECT rowid FROM album_fts WHERE album_fts MATCH ?)`, fq)
	}
	if len(where) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(where, " AND "), args
}

// albumOrder returns the ORDER BY expression for f's sort and order.
func albumOrder(f AlbumFilter) string {
	dir := "ASC"
	if strings.EqualFold(f.Order, "desc") {
		dir = "DESC"
	}
	switch f.Sort {
	case "artist":
		return fmt.Sprintf("a.album_artist COLLATE NOCASE %s, a.year, a.sort_title COLLATE NOCASE", dir)
	case "year":
		return fmt.Sprintf("IFNULL(a.year, 0) %s, a.album_artist COLLATE NOCASE, a.sort_title COLLATE NOCASE", dir)
	case "added":
		if f.Order == "" {
			dir = "DESC"
		}
		return fmt.Sprintf("a.added_at %s, a.id %s", dir, dir)
	case "random":
		seed := f.Seed
		if seed == 0 {
			seed = time.Now().UnixNano()
		}
		return fmt.Sprintf("(a.id * %d + %d) %% 1000003", (seed%997)+1009, seed%1000003)
	default:
		return fmt.Sprintf("a.sort_title COLLATE NOCASE %s, a.album_artist COLLATE NOCASE", dir)
	}
}

// Album returns an album with its discs and tracks.
func (s *Service) Album(ctx context.Context, id int64) (*Album, error) {
	row := s.queryRow(ctx, `SELECT `+albumCols+`, IFNULL(a.original_year, 0), IFNULL(a.mbid, '')`+
		albumFrom+` WHERE a.id = ?`, id)
	var a Album
	var artID sql.NullInt64
	var color, version string
	err := row.Scan(
		&a.ID,
		&a.Title,
		&a.AlbumArtist,
		&a.Year,
		&a.Compilation,
		&a.TrackCount,
		&a.DiscCount,
		&a.DurationMS,
		&a.BestFormat,
		&a.AddedAt,
		&artID,
		&color,
		&version,
		&a.StarredAt,
		&a.Rating,
		&a.InArchive,
		&a.OriginalYear,
		&a.MBID,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("album %d: %w", id, ErrNotFound)
	}
	if err != nil {
		return nil, err
	}
	if artID.Valid {
		a.Artwork = &Artwork{ID: artID.Int64, Color: color, Version: version}
	}
	a.Artists, err = s.refs(ctx, `SELECT ar.id, ar.name FROM album_artist aa JOIN artist ar ON ar.id = aa.artist_id
		WHERE aa.album_id = ? ORDER BY aa.position`, id)
	if err != nil {
		return nil, err
	}
	a.Genres, err = s.genres(
		ctx,
		`SELECT DISTINCT g.id, g.name, 0, 0 FROM genre g JOIN track_genre tg ON tg.genre_id = g.id
		JOIN visible_track t ON t.id = tg.track_id WHERE t.album_id = ? ORDER BY g.name`,
		id,
	)
	if err != nil {
		return nil, err
	}
	tracks, err := s.AlbumTracks(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := s.albumFolders(ctx, &a); err != nil {
		return nil, err
	}
	a.Discs = []Disc{}
	for _, t := range tracks {
		n := max(t.DiscNo, 1)
		if len(a.Discs) == 0 || a.Discs[len(a.Discs)-1].Number != n {
			a.Discs = append(a.Discs, Disc{Number: n})
		}
		d := &a.Discs[len(a.Discs)-1]
		d.Tracks = append(d.Tracks, t)
	}
	return &a, nil
}

// albumFolders fills in where an album's files are, and their total size.
func (s *Service) albumFolders(ctx context.Context, a *Album) error {
	rows, err := s.query(ctx, `SELECT t.root_id, r.name, r.path, t.rel_dir, COUNT(*), SUM(t.size)
		FROM visible_track t JOIN library_root r ON r.id = t.root_id WHERE t.album_id = ?
		GROUP BY t.root_id, t.rel_dir ORDER BY r.name, t.rel_dir`, a.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	a.Folders = []AlbumFolder{}
	seen := map[AlbumFolder]bool{}
	for rows.Next() {
		var f AlbumFolder
		var rootPath string
		var n int
		var size int64
		if err := rows.Scan(&f.RootID, &f.RootName, &rootPath, &f.Dir, &n, &size); err != nil {
			return err
		}
		a.FileCount += n
		a.SizeBytes += size
		// Disc folders belong to the album folder above them.
		if i := strings.LastIndex(f.Dir, "/"); i >= 0 && DiscFolder.MatchString(f.Dir[i+1:]) {
			f.Dir = f.Dir[:i]
		} else if i < 0 && f.Dir != "" && DiscFolder.MatchString(f.Dir) {
			f.Dir = ""
		}
		f.Path = filepath.Join(rootPath, filepath.FromSlash(f.Dir))
		if !seen[f] {
			seen[f] = true
			a.Folders = append(a.Folders, f)
		}
	}
	return rows.Err()
}

func (s *Service) refs(ctx context.Context, q string, args ...any) ([]ArtistRef, error) {
	rows, err := s.query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ArtistRef{}
	for rows.Next() {
		var r ArtistRef
		if err := rows.Scan(&r.ID, &r.Name); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

const trackCols = `t.id, t.title, t.artist, IFNULL(t.album_id, 0), IFNULL(a.title, ''), IFNULL(a.album_artist, ''),
	IFNULL(t.track_no, 0), IFNULL(t.disc_no, 0), IFNULL(t.year, 0), t.duration_ms, t.codec, t.container, t.mime,
	IFNULL(t.sample_rate, 0), IFNULL(t.bit_depth, 0), IFNULL(t.channels, 0), IFNULL(t.bitrate, 0), t.lossless,
	t.size, IFNULL(t.artwork_id, a.artwork_id), IFNULL(w.color, ''), IFNULL(substr(w.hash, 1, 12), ''), t.rg_track_gain, t.rg_album_gain,
	t.rg_track_peak, t.rg_album_peak, IFNULL(t.mbid, ''), t.rel_dir, t.path, IFNULL(tst.starred_at, 0),
	IFNULL(tst.rating, 0), IFNULL(tst.play_count, 0)`

// trackFrom reads every visible track; listedFrom leaves out copies in other formats.
const (
	trackFrom  = ` FROM visible_track t` + trackJoins
	listedFrom = ` FROM listed_track t` + trackJoins
)

const trackJoins = ` LEFT JOIN album a ON a.id = t.album_id
	LEFT JOIN artwork w ON w.id = IFNULL(t.artwork_id, a.artwork_id)
	LEFT JOIN track_stats tst ON tst.track_id = t.id`

func scanTrack(sc interface{ Scan(...any) error }) (Track, error) {
	var t Track
	var artID sql.NullInt64
	var color, version, relDir, path string
	err := sc.Scan(
		&t.ID,
		&t.Title,
		&t.Artist,
		&t.AlbumID,
		&t.Album,
		&t.AlbumArtist,
		&t.TrackNo,
		&t.DiscNo,
		&t.Year,
		&t.DurationMS,
		&t.Codec,
		&t.Container,
		&t.MIME,
		&t.SampleRate,
		&t.BitDepth,
		&t.Channels,
		&t.Bitrate,
		&t.Lossless,
		&t.Size,
		&artID,
		&color,
		&version,
		&t.RGTrackGain,
		&t.RGAlbumGain,
		&t.RGTrackPeak,
		&t.RGAlbumPeak,
		&t.MBID,
		&relDir,
		&path,
		&t.StarredAt,
		&t.Rating,
		&t.PlayCount,
	)
	if artID.Valid {
		t.Artwork = &Artwork{ID: artID.Int64, Color: color, Version: version}
	}
	base := path[strings.LastIndexAny(path, `/\`)+1:]
	if relDir != "" {
		t.RelPath = relDir + "/" + base
	} else {
		t.RelPath = base
	}
	return t, err
}

func (s *Service) queryTracks(ctx context.Context, q string, args ...any) ([]Track, error) {
	rows, err := s.query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Track{}
	for rows.Next() {
		t, err := scanTrack(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// AlbumTracks returns an album's tracks in disc and track order.
func (s *Service) AlbumTracks(ctx context.Context, albumID int64) ([]Track, error) {
	return s.queryTracks(ctx, `SELECT `+trackCols+listedFrom+` WHERE t.album_id = ?
		ORDER BY IFNULL(t.disc_no, 1), IFNULL(t.track_no, 0), t.path`, albumID)
}

// ArtistTracks returns every track by an artist (as track or album artist), album by album.
func (s *Service) ArtistTracks(ctx context.Context, artistID int64) ([]Track, error) {
	return s.queryTracks(ctx, `SELECT `+trackCols+listedFrom+`
		WHERE t.id IN (SELECT track_id FROM track_artist WHERE artist_id = ?)
		   OR t.album_id IN (SELECT album_id FROM album_artist WHERE artist_id = ?)
		ORDER BY IFNULL(a.year, 0), a.sort_title, IFNULL(t.disc_no, 1), IFNULL(t.track_no, 0)`, artistID, artistID)
}

// Track returns one track with its artists and genres.
func (s *Service) Track(ctx context.Context, id int64) (*Track, error) {
	ts, err := s.queryTracks(ctx, `SELECT `+trackCols+trackFrom+` WHERE t.id = ?`, id)
	if err != nil {
		return nil, err
	}
	if len(ts) == 0 {
		return nil, fmt.Errorf("track %d: %w", id, ErrNotFound)
	}
	t := ts[0]
	t.Artists, err = s.refs(ctx, `SELECT ar.id, ar.name FROM track_artist ta JOIN artist ar ON ar.id = ta.artist_id
		WHERE ta.track_id = ? AND ta.role = 'artist' ORDER BY ta.position`, id)
	if err != nil {
		return nil, err
	}
	gs, err := s.genres(ctx, `SELECT g.id, g.name, 0, 0 FROM genre g JOIN track_genre tg ON tg.genre_id = g.id
		WHERE tg.track_id = ? ORDER BY g.name`, id)
	if err != nil {
		return nil, err
	}
	for _, g := range gs {
		t.Genres = append(t.Genres, g.Name)
	}
	f, err := s.TrackFile(ctx, id)
	if err != nil {
		return nil, err
	}
	t.Path, t.FileModifiedAt = f.Path, f.MTime
	return &t, nil
}

// Tracks returns tracks by id, in the order given. Unknown ids are skipped.
func (s *Service) Tracks(ctx context.Context, ids []int64) ([]Track, error) {
	if len(ids) == 0 {
		return []Track{}, nil
	}
	byID := map[int64]Track{}
	for start := 0; start < len(ids); start += 500 {
		chunk := ids[start:min(start+500, len(ids))]
		ph := strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		ts, err := s.queryTracks(ctx, `SELECT `+trackCols+trackFrom+` WHERE t.id IN (`+ph+`)`, args...)
		if err != nil {
			return nil, err
		}
		for _, t := range ts {
			byID[t.ID] = t
		}
	}
	out := make([]Track, 0, len(ids))
	for _, id := range ids {
		if t, ok := byID[id]; ok {
			out = append(out, t)
		}
	}
	return out, nil
}

// TrackFile returns what the stream service needs to serve a track.
func (s *Service) TrackFile(ctx context.Context, id int64) (*TrackFile, error) {
	var f TrackFile
	err := s.queryRow(ctx, `SELECT id, path, mime, size, mtime, codec, container FROM visible_track WHERE id = ?`, id).
		Scan(&f.ID, &f.Path, &f.MIME, &f.Size, &f.MTime, &f.Codec, &f.Container)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("track %d: %w", id, ErrNotFound)
	}
	return &f, err
}

// ArtistFilter selects artists.
type ArtistFilter struct {
	Role   string // albumartist (default) | artist | composer
	Query  string
	Limit  int
	Cursor string
}

// Artists lists artists.
func (s *Service) Artists(ctx context.Context, f ArtistFilter) (Page[ArtistSummary], error) {
	offset, err := DecodeCursor(f.Cursor)
	if err != nil {
		return Page[ArtistSummary]{}, err
	}
	limit := clampLimit(f.Limit, 200)
	var member string
	var args []any
	switch f.Role {
	case "artist", "composer", "conductor":
		member = `ar.id IN (SELECT ta.artist_id FROM track_artist ta JOIN visible_track t ON t.id = ta.track_id WHERE ta.role = ?)`
		args = append(args, f.Role)
	default:
		member = `ar.id IN (SELECT aa.artist_id FROM album_artist aa JOIN visible_album a ON a.id = aa.album_id)`
	}
	if fq := ftsQuery(f.Query); fq != "" {
		member += ` AND ar.id IN (SELECT rowid FROM artist_fts WHERE artist_fts MATCH ?)`
		args = append(args, fq)
	}
	var total int
	if err := s.queryRow(ctx, `SELECT COUNT(*) FROM visible_artist ar WHERE `+member, args...).
		Scan(&total); err != nil {
		return Page[ArtistSummary]{}, err
	}
	items, err := s.queryArtists(ctx, `WHERE `+member+` ORDER BY ar.sort_name COLLATE NOCASE LIMIT ? OFFSET ?`,
		append(args, limit, offset)...)
	if err != nil {
		return Page[ArtistSummary]{}, err
	}
	return Page[ArtistSummary]{Items: items, Total: total, Next: nextCursor(offset, len(items), total)}, nil
}

// artistArt is the artwork id of an artist's newest album that has one.
const artistArt = `(SELECT a.artwork_id FROM album_artist aa JOIN visible_album a ON a.id = aa.album_id
		  WHERE aa.artist_id = ar.id AND a.artwork_id IS NOT NULL ORDER BY a.year DESC LIMIT 1)`

func (s *Service) queryArtists(ctx context.Context, tail string, args ...any) ([]ArtistSummary, error) {
	rows, err := s.query(ctx, `SELECT ar.id, ar.name, ar.sort_name,
		(SELECT COUNT(*) FROM album_artist aa JOIN visible_album a ON a.id = aa.album_id WHERE aa.artist_id = ar.id),
		(SELECT COUNT(*) FROM track_artist ta JOIN listed_track t ON t.id = ta.track_id
		  WHERE ta.artist_id = ar.id AND ta.role = 'artist'),
		`+artistArt+`,
		IFNULL((SELECT substr(hash, 1, 12) FROM artwork WHERE id = `+artistArt+`), ''),
		IFNULL((SELECT starred_at FROM artist_stats WHERE artist_id = ar.id), 0),
		IFNULL((SELECT rating FROM artist_stats WHERE artist_id = ar.id), 0)
		FROM visible_artist ar `+tail, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ArtistSummary{}
	for rows.Next() {
		var a ArtistSummary
		var art sql.NullInt64
		var version string
		if err := rows.Scan(
			&a.ID,
			&a.Name,
			&a.SortName,
			&a.AlbumCount,
			&a.TrackCount,
			&art,
			&version,
			&a.StarredAt,
			&a.Rating,
		); err != nil {
			return nil, err
		}
		if art.Valid {
			a.Artwork = &Artwork{ID: art.Int64, Version: version}
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// Artist returns an artist with albums grouped into own albums, compilations and appearances.
func (s *Service) Artist(ctx context.Context, id int64) (*Artist, error) {
	as, err := s.queryArtists(ctx, `WHERE ar.id = ?`, id)
	if err != nil {
		return nil, err
	}
	if len(as) == 0 {
		return nil, fmt.Errorf("artist %d: %w", id, ErrNotFound)
	}
	a := &Artist{
		ArtistSummary: as[0],
		Albums:        []AlbumSummary{},
		Compilations:  []AlbumSummary{},
		AppearsOn:     []AlbumSummary{},
	}
	own, err := s.queryAlbums(ctx, `SELECT `+albumCols+albumFrom+`
		WHERE a.id IN (SELECT album_id FROM album_artist WHERE artist_id = ?) ORDER BY IFNULL(a.year, 9999), a.sort_title`, id)
	if err != nil {
		return nil, err
	}
	for _, al := range own {
		if al.Compilation {
			a.Compilations = append(a.Compilations, al)
		} else {
			a.Albums = append(a.Albums, al)
		}
	}
	a.AppearsOn, err = s.queryAlbums(ctx, `SELECT `+albumCols+albumFrom+`
		WHERE a.id IN (SELECT t.album_id FROM visible_track t JOIN track_artist ta ON ta.track_id = t.id WHERE ta.artist_id = ?)
		  AND a.id NOT IN (SELECT album_id FROM album_artist WHERE artist_id = ?)
		ORDER BY IFNULL(a.year, 9999), a.sort_title`, id, id)
	if err != nil {
		return nil, err
	}
	return a, nil
}

func (s *Service) genres(ctx context.Context, q string, args ...any) ([]Genre, error) {
	rows, err := s.query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Genre{}
	for rows.Next() {
		var g Genre
		if err := rows.Scan(&g.ID, &g.Name, &g.AlbumCount, &g.TrackCount); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// Genres lists genres with album and track counts.
func (s *Service) Genres(ctx context.Context) ([]Genre, error) {
	return s.genres(ctx, `SELECT g.id, g.name, COUNT(DISTINCT t.album_id), COUNT(*)
		FROM genre g JOIN track_genre tg ON tg.genre_id = g.id JOIN listed_track t ON t.id = tg.track_id
		GROUP BY g.id ORDER BY g.name COLLATE NOCASE`)
}

// Genre returns one genre with counts.
func (s *Service) Genre(ctx context.Context, id int64) (*Genre, error) {
	gs, err := s.genres(ctx, `SELECT g.id, g.name, COUNT(DISTINCT t.album_id), COUNT(t.id)
		FROM genre g JOIN track_genre tg ON tg.genre_id = g.id JOIN listed_track t ON t.id = tg.track_id
		WHERE g.id = ? GROUP BY g.id`, id)
	if err != nil {
		return nil, err
	}
	if len(gs) == 0 {
		return nil, fmt.Errorf("genre %d: %w", id, ErrNotFound)
	}
	return &gs[0], nil
}

// Decades lists the decades that have albums, newest first. Albums without a year are left out.
func (s *Service) Decades(ctx context.Context) ([]Decade, error) {
	rows, err := s.query(ctx, `SELECT (year / 10) * 10 AS d, COUNT(*) FROM visible_album
		WHERE year > 0 GROUP BY d ORDER BY d DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Decade{}
	for rows.Next() {
		var d Decade
		if err := rows.Scan(&d.Year, &d.AlbumCount); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// Search runs a prefix search over artists, albums and tracks.
func (s *Service) Search(ctx context.Context, q string, types []string, limit int) (*SearchResult, error) {
	res := &SearchResult{Artists: []ArtistSummary{}, Albums: []AlbumSummary{}, Tracks: []Track{}}
	fq := ftsQuery(q)
	if fq == "" {
		return res, nil
	}
	limit = clampLimit(limit, 20)
	want := func(t string) bool {
		if len(types) == 0 {
			return true
		}
		return slices.Contains(types, t)
	}
	var err error
	if want("artist") {
		res.Artists, err = s.queryArtists(ctx, `JOIN (SELECT rowid, rank FROM artist_fts WHERE artist_fts MATCH ?) f
			ON f.rowid = ar.id ORDER BY f.rank LIMIT ?`, fq, limit)
		if err != nil {
			return nil, err
		}
	}
	if want("album") {
		res.Albums, err = s.queryAlbums(ctx, `SELECT `+albumCols+albumFrom+`
			JOIN (SELECT rowid, rank FROM album_fts WHERE album_fts MATCH ?) f ON f.rowid = a.id
			ORDER BY f.rank LIMIT ?`, fq, limit)
		if err != nil {
			return nil, err
		}
	}
	if want("track") {
		res.Tracks, err = s.queryTracks(ctx, `SELECT `+trackCols+listedFrom+`
			JOIN (SELECT rowid, rank FROM track_fts WHERE track_fts MATCH ?) f ON f.rowid = t.id
			ORDER BY f.rank LIMIT ?`, fq, limit)
		if err != nil {
			return nil, err
		}
	}
	return res, nil
}

// RecentlyAdded returns the newest albums.
func (s *Service) RecentlyAdded(ctx context.Context, limit int) ([]AlbumSummary, error) {
	return s.queryAlbums(
		ctx,
		`SELECT `+albumCols+albumFrom+` ORDER BY a.added_at DESC, a.id DESC LIMIT ?`,
		clampLimit(limit, 20),
	)
}

// RecentlyPlayed returns albums by their most recent play.
func (s *Service) RecentlyPlayed(ctx context.Context, limit int) ([]AlbumSummary, error) {
	return s.queryAlbums(ctx, `SELECT `+albumCols+albumFrom+`
		JOIN (SELECT t.album_id, MAX(h.played_at) AS last FROM play_history h JOIN visible_track t ON t.id = h.track_id
		      GROUP BY t.album_id) p ON p.album_id = a.id
		ORDER BY p.last DESC LIMIT ?`, clampLimit(limit, 20))
}

// RandomAlbums returns random albums.
func (s *Service) RandomAlbums(ctx context.Context, limit int) ([]AlbumSummary, error) {
	return s.queryAlbums(ctx, `SELECT `+albumCols+albumFrom+` ORDER BY random() LIMIT ?`, clampLimit(limit, 20))
}

// Stats summarises the visible library. LastScanAt is the later of the newest track change,
// switched-off folders included, and kv.library_changed_at, which the scanner moves on with
// every change, deletions and switched folders included, so it never moves back.
func (s *Service) Stats(ctx context.Context) (*Stats, error) {
	var st Stats
	err := s.queryRow(ctx, `SELECT
		(SELECT COUNT(*) FROM listed_track), (SELECT COUNT(*) FROM visible_album),
		(SELECT COUNT(DISTINCT aa.artist_id) FROM album_artist aa JOIN visible_album a ON a.id = aa.album_id),
		(SELECT COUNT(DISTINCT tg.genre_id) FROM track_genre tg JOIN visible_track t ON t.id = tg.track_id),
		(SELECT IFNULL(SUM(duration_ms), 0) FROM listed_track), (SELECT IFNULL(SUM(size), 0) FROM visible_track),
		MAX((SELECT IFNULL(MAX(updated_at), 0) FROM track),
			IFNULL((SELECT CAST(value AS INTEGER) FROM kv WHERE key = ?), 0))`, store.KeyLibraryChangedAt).
		Scan(&st.Tracks, &st.Albums, &st.Artists, &st.Genres, &st.DurationMS, &st.SizeBytes, &st.LastScanAt)
	if err != nil {
		return nil, err
	}
	st.UpdateID, err = store.SystemUpdateID(ctx, s.db.R)
	return &st, err
}

// Folder lists a folder. path is "" (the roots) or "<rootId>" or "<rootId>/<relative dir>".
func (s *Service) Folder(ctx context.Context, path string) (*Folder, error) {
	path = strings.Trim(path, "/")
	if path == "" {
		return s.rootFolders(ctx)
	}
	rootPart, rel, _ := strings.Cut(path, "/")
	rootID, err := strconv.ParseInt(rootPart, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("folder %q: %w", path, ErrNotFound)
	}
	var rootName string
	if err := s.queryRow(ctx, `SELECT name FROM library_root WHERE id = ? AND enabled = 1`, rootID).
		Scan(&rootName); err != nil {
		return nil, fmt.Errorf("folder %q: %w", path, ErrNotFound)
	}
	children, found, err := s.childFolders(ctx, rootID, rel)
	if err != nil {
		return nil, err
	}
	if !found && rel != "" {
		return nil, fmt.Errorf("folder %q: %w", path, ErrNotFound)
	}
	f := &Folder{Path: path, Name: rootName, Folders: []FolderEntry{}}
	parent := rootPart
	if rel != "" {
		f.Name = rel[strings.LastIndex(rel, "/")+1:]
		parent += "/" + rel
	}
	for name, n := range children {
		f.Folders = append(f.Folders, FolderEntry{Name: name, Path: parent + "/" + name, TrackCount: n})
	}
	sort.Slice(f.Folders, func(i, j int) bool {
		return strings.ToLower(f.Folders[i].Name) < strings.ToLower(f.Folders[j].Name)
	})
	f.Parent = folderParent(rootPart, rel)
	f.Tracks, err = s.queryTracks(ctx, `SELECT `+trackCols+trackFrom+` WHERE t.root_id = ? AND t.rel_dir = ?
		ORDER BY IFNULL(t.disc_no, 1), IFNULL(t.track_no, 0), t.path`, rootID, rel)
	if err != nil {
		return nil, err
	}
	for _, t := range f.Tracks {
		if t.Artwork != nil {
			f.Artwork = t.Artwork
			break
		}
	}
	return f, nil
}

// childFolders counts visible tracks per subfolder of rel; found reports any track under rel.
func (s *Service) childFolders(ctx context.Context, rootID int64, rel string) (map[string]int, bool, error) {
	rows, err := s.query(ctx, `SELECT rel_dir, COUNT(*) FROM visible_track WHERE root_id = ?
		AND (? = '' OR rel_dir = ? OR (rel_dir >= ? AND rel_dir < ?)) GROUP BY rel_dir`,
		rootID, rel, rel, rel+"/", rel+"0")
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	children := map[string]int{}
	found := false
	for rows.Next() {
		var dir string
		var n int
		if err := rows.Scan(&dir, &n); err != nil {
			return nil, false, err
		}
		found = true
		if dir == rel {
			continue
		}
		rest := strings.TrimPrefix(strings.TrimPrefix(dir, rel), "/")
		child, _, _ := strings.Cut(rest, "/")
		children[child] += n
	}
	return children, found, rows.Err()
}

// folderParent returns the path of rel's parent: "" for a root, the root for a top-level folder.
func folderParent(rootPart, rel string) *string {
	parent := ""
	if rel != "" {
		parent = rootPart
		if before, _, ok := strings.CutLast(rel, "/"); ok {
			parent += "/" + before
		}
	}
	return &parent
}

func (s *Service) rootFolders(ctx context.Context) (*Folder, error) {
	rows, err := s.query(ctx, `SELECT r.id, r.name, (SELECT COUNT(*) FROM visible_track t WHERE t.root_id = r.id)
		FROM library_root r WHERE r.enabled = 1 ORDER BY r.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	f := &Folder{Path: "", Name: "Folders", Folders: []FolderEntry{}, Tracks: []Track{}}
	for rows.Next() {
		var id int64
		var e FolderEntry
		if err := rows.Scan(&id, &e.Name, &e.TrackCount); err != nil {
			return nil, err
		}
		e.Path = strconv.FormatInt(id, 10)
		f.Folders = append(f.Folders, e)
	}
	return f, rows.Err()
}

// FolderTracks returns every track under a folder path, recursively, in path order.
func (s *Service) FolderTracks(ctx context.Context, path string) ([]Track, error) {
	path = strings.Trim(path, "/")
	rootPart, rel, _ := strings.Cut(path, "/")
	rootID, err := strconv.ParseInt(rootPart, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("folder %q: %w", path, ErrNotFound)
	}
	return s.queryTracks(ctx, `SELECT `+trackCols+trackFrom+` WHERE t.root_id = ?
		AND (? = '' OR t.rel_dir = ? OR (t.rel_dir >= ? AND t.rel_dir < ?))
		ORDER BY t.rel_dir, IFNULL(t.disc_no, 1), IFNULL(t.track_no, 0), t.path`, rootID, rel, rel, rel+"/", rel+"0")
}

// RandomSeed returns a seed for paginated random album lists.
func RandomSeed() int64 { return rand.Int64N(1 << 40) }
