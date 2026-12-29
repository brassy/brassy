package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Kind names what a star, rating or detail lookup applies to.
type Kind string

// Kinds that can be starred and rated.
const (
	KindTrack  Kind = "track"
	KindAlbum  Kind = "album"
	KindArtist Kind = "artist"
)

// statsTable returns the table and key column holding a kind's stars and ratings.
func statsTable(k Kind) (table, key string, err error) {
	switch k {
	case KindTrack:
		return "track_stats", "track_id", nil
	case KindAlbum:
		return "album_stats", "album_id", nil
	case KindArtist:
		return "artist_stats", "artist_id", nil
	}
	return "", "", fmt.Errorf("kind %q: %w", k, ErrInvalid)
}

func entityTable(k Kind) string {
	switch k {
	case KindAlbum:
		return "visible_album"
	case KindArtist:
		return "visible_artist"
	default:
		return "visible_track"
	}
}

// Annotation is what a listener has recorded about a track, album or artist.
// Times are Unix seconds; zero means never.
type Annotation struct {
	PlayCount  int64
	LastPlayed int64
	StarredAt  int64
	Rating     int // 1–5, or 0 for none
}

// TrackDetails is per-track data that lists of tracks leave out.
type TrackDetails struct {
	Annotation
	AddedAt      int64
	Artists      []ArtistRef
	AlbumArtists []ArtistRef
	Genres       []string
}

// AlbumDetails is per-album data that lists of albums leave out.
type AlbumDetails struct {
	Annotation
	OriginalYear int
	MBID         string
	Artists      []ArtistRef
	Genres       []string
}

// ArtistDetails is per-artist data that lists of artists leave out.
type ArtistDetails struct {
	Annotation
}

// eachChunk calls fn with ids in chunks small enough for an IN (...) list.
func eachChunk(ids []int64, fn func(ph string, args []any) error) error {
	for start := 0; start < len(ids); start += 500 {
		chunk := ids[start:min(start+500, len(ids))]
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		if err := fn(strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ","), args); err != nil {
			return err
		}
	}
	return nil
}

// eachRow runs q and calls fn for every row.
func (s *Service) eachRow(
	ctx context.Context,
	q string,
	args []any,
	fn func(sc interface{ Scan(...any) error }) error,
) error {
	rows, err := s.query(ctx, q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := fn(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// TrackDetails returns stats, artists and genres for tracks, keyed by track id.
func (s *Service) TrackDetails(ctx context.Context, ids []int64) (map[int64]*TrackDetails, error) {
	out := make(map[int64]*TrackDetails, len(ids))
	err := eachChunk(ids, func(ph string, args []any) error {
		err := s.eachRow(ctx, `SELECT t.id, t.added_at, IFNULL(st.play_count, 0), IFNULL(st.last_played, 0),
			IFNULL(st.starred_at, 0), IFNULL(st.rating, 0)
			FROM visible_track t LEFT JOIN track_stats st ON st.track_id = t.id WHERE t.id IN (`+ph+`)`, args,
			func(sc interface{ Scan(...any) error }) error {
				var id int64
				d := &TrackDetails{}
				if err := sc.Scan(&id, &d.AddedAt, &d.PlayCount, &d.LastPlayed, &d.StarredAt, &d.Rating); err != nil {
					return err
				}
				out[id] = d
				return nil
			})
		if err != nil {
			return err
		}
		err = s.eachRow(
			ctx,
			`SELECT ta.track_id, ar.id, ar.name FROM track_artist ta JOIN artist ar ON ar.id = ta.artist_id
			WHERE ta.role = 'artist' AND ta.track_id IN (`+ph+`) ORDER BY ta.track_id, ta.position`,
			args,
			func(sc interface{ Scan(...any) error }) error {
				var id int64
				var r ArtistRef
				if err := sc.Scan(&id, &r.ID, &r.Name); err != nil {
					return err
				}
				if d := out[id]; d != nil {
					d.Artists = append(d.Artists, r)
				}
				return nil
			},
		)
		if err != nil {
			return err
		}
		err = s.eachRow(
			ctx,
			`SELECT t.id, ar.id, ar.name FROM visible_track t JOIN album_artist aa ON aa.album_id = t.album_id
			JOIN artist ar ON ar.id = aa.artist_id WHERE t.id IN (`+ph+`) ORDER BY t.id, aa.position`,
			args,
			func(sc interface{ Scan(...any) error }) error {
				var id int64
				var r ArtistRef
				if err := sc.Scan(&id, &r.ID, &r.Name); err != nil {
					return err
				}
				if d := out[id]; d != nil {
					d.AlbumArtists = append(d.AlbumArtists, r)
				}
				return nil
			},
		)
		if err != nil {
			return err
		}
		return s.eachRow(ctx, `SELECT tg.track_id, g.name FROM track_genre tg JOIN genre g ON g.id = tg.genre_id
			WHERE tg.track_id IN (`+ph+`) ORDER BY tg.track_id, g.name COLLATE NOCASE`, args,
			func(sc interface{ Scan(...any) error }) error {
				var id int64
				var g string
				if err := sc.Scan(&id, &g); err != nil {
					return err
				}
				if d := out[id]; d != nil {
					d.Genres = append(d.Genres, g)
				}
				return nil
			})
	})
	return out, err
}

// AlbumDetails returns stats, artists and genres for albums, keyed by album id.
// An album's play count is the sum of its tracks' play counts.
func (s *Service) AlbumDetails(ctx context.Context, ids []int64) (map[int64]*AlbumDetails, error) {
	out := make(map[int64]*AlbumDetails, len(ids))
	err := eachChunk(ids, func(ph string, args []any) error {
		err := s.eachRow(ctx, `SELECT a.id, IFNULL(a.original_year, 0), IFNULL(a.mbid, ''),
			IFNULL(st.starred_at, 0), IFNULL(st.rating, 0),
			(SELECT IFNULL(SUM(ts.play_count), 0) FROM visible_track t JOIN track_stats ts ON ts.track_id = t.id WHERE t.album_id = a.id),
			(SELECT IFNULL(MAX(ts.last_played), 0) FROM visible_track t JOIN track_stats ts ON ts.track_id = t.id WHERE t.album_id = a.id)
			FROM visible_album a LEFT JOIN album_stats st ON st.album_id = a.id WHERE a.id IN (`+ph+`)`, args,
			func(sc interface{ Scan(...any) error }) error {
				var id int64
				d := &AlbumDetails{}
				if err := sc.Scan(
					&id,
					&d.OriginalYear,
					&d.MBID,
					&d.StarredAt,
					&d.Rating,
					&d.PlayCount,
					&d.LastPlayed,
				); err != nil {
					return err
				}
				out[id] = d
				return nil
			})
		if err != nil {
			return err
		}
		err = s.eachRow(
			ctx,
			`SELECT aa.album_id, ar.id, ar.name FROM album_artist aa JOIN artist ar ON ar.id = aa.artist_id
			WHERE aa.album_id IN (`+ph+`) ORDER BY aa.album_id, aa.position`,
			args,
			func(sc interface{ Scan(...any) error }) error {
				var id int64
				var r ArtistRef
				if err := sc.Scan(&id, &r.ID, &r.Name); err != nil {
					return err
				}
				if d := out[id]; d != nil {
					d.Artists = append(d.Artists, r)
				}
				return nil
			},
		)
		if err != nil {
			return err
		}
		return s.eachRow(
			ctx,
			`SELECT DISTINCT t.album_id, g.name FROM visible_track t JOIN track_genre tg ON tg.track_id = t.id
			JOIN genre g ON g.id = tg.genre_id WHERE t.album_id IN (`+ph+`) ORDER BY t.album_id, g.name COLLATE NOCASE`,
			args,
			func(sc interface{ Scan(...any) error }) error {
				var id int64
				var g string
				if err := sc.Scan(&id, &g); err != nil {
					return err
				}
				if d := out[id]; d != nil {
					d.Genres = append(d.Genres, g)
				}
				return nil
			},
		)
	})
	return out, err
}

// ArtistDetails returns stars and ratings for artists, keyed by artist id.
func (s *Service) ArtistDetails(ctx context.Context, ids []int64) (map[int64]*ArtistDetails, error) {
	out := make(map[int64]*ArtistDetails, len(ids))
	err := eachChunk(ids, func(ph string, args []any) error {
		return s.eachRow(ctx, `SELECT ar.id, IFNULL(st.starred_at, 0), IFNULL(st.rating, 0)
			FROM visible_artist ar LEFT JOIN artist_stats st ON st.artist_id = ar.id WHERE ar.id IN (`+ph+`)`, args,
			func(sc interface{ Scan(...any) error }) error {
				var id int64
				d := &ArtistDetails{}
				if err := sc.Scan(&id, &d.StarredAt, &d.Rating); err != nil {
					return err
				}
				out[id] = d
				return nil
			})
	})
	return out, err
}

// SetStarred stars or unstars tracks, albums or artists. Starring again keeps the
// original time. Unknown ids fail with ErrNotFound and leave nothing changed.
func (s *Service) SetStarred(ctx context.Context, k Kind, ids []int64, starred bool) error {
	table, key, err := statsTable(k)
	if err != nil {
		return err
	}
	var at any
	if starred {
		at = time.Now().Unix()
	}
	return s.db.InTx(ctx, func(tx *sql.Tx) error {
		for _, id := range ids {
			res, err := tx.ExecContext(ctx, `INSERT INTO `+table+`(`+key+`, starred_at)
				SELECT ?, ? WHERE EXISTS (SELECT 1 FROM `+entityTable(k)+` WHERE id = ?)
				ON CONFLICT(`+key+`) DO UPDATE SET starred_at = CASE WHEN excluded.starred_at IS NULL THEN NULL
					ELSE IFNULL(starred_at, excluded.starred_at) END`, id, at, id)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return fmt.Errorf("%s %d: %w", k, id, ErrNotFound)
			}
		}
		return nil
	})
}

// SetRating rates a track, album or artist from 1 to 5; 0 removes the rating.
func (s *Service) SetRating(ctx context.Context, k Kind, id int64, rating int) error {
	if rating < 0 || rating > 5 {
		return fmt.Errorf("rating %d: %w", rating, ErrInvalid)
	}
	table, key, err := statsTable(k)
	if err != nil {
		return err
	}
	var r any
	if rating > 0 {
		r = rating
	}
	return s.db.InTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO `+table+`(`+key+`, rating)
			SELECT ?, ? WHERE EXISTS (SELECT 1 FROM `+entityTable(k)+` WHERE id = ?)
			ON CONFLICT(`+key+`) DO UPDATE SET rating = excluded.rating`, id, r, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("%s %d: %w", k, id, ErrNotFound)
		}
		return nil
	})
}

// RecordPlay logs a play of a track in the history and the track statistics.
// device names the player or client; it may be empty.
func (s *Service) RecordPlay(ctx context.Context, trackID int64, device string, at time.Time) error {
	when := at.Unix()
	return s.db.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO play_history(track_id, device_id, played_at)
			SELECT ?, ?, ? WHERE EXISTS (SELECT 1 FROM visible_track WHERE id = ?)`, trackID, nullIfEmpty(device), when, trackID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO track_stats(track_id, play_count, last_played)
			SELECT ?, 1, ? WHERE EXISTS (SELECT 1 FROM visible_track WHERE id = ?)
			ON CONFLICT(track_id) DO UPDATE SET play_count = play_count + 1,
				last_played = MAX(IFNULL(last_played, 0), excluded.last_played)`,
			trackID, when, trackID)
		return err
	})
}

// Starred returns the starred artists, albums and tracks, most recently starred first.
func (s *Service) Starred(ctx context.Context) (*SearchResult, error) {
	res := &SearchResult{}
	var err error
	res.Artists, err = s.queryArtists(ctx, `JOIN artist_stats st ON st.artist_id = ar.id
		WHERE st.starred_at IS NOT NULL ORDER BY st.starred_at DESC`)
	if err != nil {
		return nil, err
	}
	res.Albums, err = s.queryAlbums(ctx, `SELECT `+albumCols+albumFrom+` JOIN album_stats st ON st.album_id = a.id
		WHERE st.starred_at IS NOT NULL ORDER BY st.starred_at DESC`)
	if err != nil {
		return nil, err
	}
	res.Tracks, err = s.queryTracks(ctx, `SELECT `+trackCols+trackFrom+` JOIN track_stats st ON st.track_id = t.id
		WHERE st.starred_at IS NOT NULL ORDER BY st.starred_at DESC`)
	if err != nil {
		return nil, err
	}
	return res, nil
}

// AlbumsByActivity lists albums by what was done with them: "frequent" (most played),
// "recent" (most recently played), "starred" or "highest" (best rated). Albums without
// that activity are left out.
func (s *Service) AlbumsByActivity(ctx context.Context, activity string, limit, offset int) ([]AlbumSummary, error) {
	limit = clampLimit(limit, 10)
	offset = max(offset, 0)
	var q string
	switch activity {
	case "frequent":
		q = `JOIN (SELECT t.album_id, SUM(ts.play_count) AS n FROM visible_track t JOIN track_stats ts ON ts.track_id = t.id
			GROUP BY t.album_id) p ON p.album_id = a.id WHERE p.n > 0 ORDER BY p.n DESC, a.id`
	case "recent":
		q = `JOIN (SELECT t.album_id, MAX(ts.last_played) AS last FROM visible_track t JOIN track_stats ts ON ts.track_id = t.id
			GROUP BY t.album_id) p ON p.album_id = a.id WHERE p.last > 0 ORDER BY p.last DESC, a.id`
	case "starred":
		q = `JOIN album_stats st ON st.album_id = a.id WHERE st.starred_at IS NOT NULL ORDER BY st.starred_at DESC, a.id`
	case "highest":
		q = `JOIN album_stats st ON st.album_id = a.id WHERE st.rating > 0 ORDER BY st.rating DESC, a.sort_title COLLATE NOCASE`
	default:
		return nil, fmt.Errorf("activity %q: %w", activity, ErrInvalid)
	}
	return s.queryAlbums(ctx, `SELECT `+albumCols+albumFrom+` `+q+` LIMIT ? OFFSET ?`, limit, offset)
}

// TrackFilter selects tracks for ListTracks.
type TrackFilter struct {
	GenreID  int64
	YearFrom int // inclusive; 0 for no bound
	YearTo   int // inclusive; 0 for no bound
	Random   bool
	Limit    int
	Offset   int
}

// ListTracks lists tracks in album order, or randomly.
func (s *Service) ListTracks(ctx context.Context, f TrackFilter) ([]Track, error) {
	var where []string
	var args []any
	if f.GenreID > 0 {
		where = append(where, `t.id IN (SELECT track_id FROM track_genre WHERE genre_id = ?)`)
		args = append(args, f.GenreID)
	}
	if f.YearFrom > 0 {
		where = append(where, `IFNULL(t.year, a.year) >= ?`)
		args = append(args, f.YearFrom)
	}
	if f.YearTo > 0 {
		where = append(where, `IFNULL(t.year, a.year) <= ?`)
		args = append(args, f.YearTo)
	}
	cond := ""
	if len(where) > 0 {
		cond = ` WHERE ` + strings.Join(where, " AND ")
	}
	order := ` ORDER BY a.sort_title COLLATE NOCASE, t.album_id, IFNULL(t.disc_no, 1), IFNULL(t.track_no, 0), t.path`
	if f.Random {
		order = ` ORDER BY random()`
	}
	return s.queryTracks(ctx, `SELECT `+trackCols+listedFrom+cond+order+` LIMIT ? OFFSET ?`,
		append(args, clampLimit(f.Limit, 10), max(f.Offset, 0))...)
}

// Window is one page of a list.
type Window struct {
	Limit  int // 0 returns nothing
	Offset int
}

// SearchWindows searches artists, albums and tracks, each with its own page. An empty
// query lists everything: album artists by name, albums by title and tracks in album order.
func (s *Service) SearchWindows(ctx context.Context, q string, artists, albums, tracks Window) (*SearchResult, error) {
	res := &SearchResult{Artists: []ArtistSummary{}, Albums: []AlbumSummary{}, Tracks: []Track{}}
	fq := ftsQuery(q)
	if fq == "" && strings.TrimSpace(q) != "" {
		return res, nil // only punctuation
	}
	var err error
	if artists.Limit > 0 {
		lim, off := min(artists.Limit, MaxLimit), max(artists.Offset, 0)
		if fq == "" {
			res.Artists, err = s.queryArtists(
				ctx,
				`WHERE ar.id IN (SELECT aa.artist_id FROM album_artist aa JOIN visible_album a ON a.id = aa.album_id)
				ORDER BY ar.sort_name COLLATE NOCASE LIMIT ? OFFSET ?`,
				lim,
				off,
			)
		} else {
			res.Artists, err = s.queryArtists(ctx, `JOIN (SELECT rowid, rank FROM artist_fts WHERE artist_fts MATCH ?) f
				ON f.rowid = ar.id ORDER BY f.rank LIMIT ? OFFSET ?`, fq, lim, off)
		}
		if err != nil {
			return nil, err
		}
	}
	if albums.Limit > 0 {
		lim, off := min(albums.Limit, MaxLimit), max(albums.Offset, 0)
		if fq == "" {
			res.Albums, err = s.queryAlbums(ctx, `SELECT `+albumCols+albumFrom+`
				ORDER BY a.sort_title COLLATE NOCASE, a.id LIMIT ? OFFSET ?`, lim, off)
		} else {
			res.Albums, err = s.queryAlbums(ctx, `SELECT `+albumCols+albumFrom+`
				JOIN (SELECT rowid, rank FROM album_fts WHERE album_fts MATCH ?) f ON f.rowid = a.id
				ORDER BY f.rank LIMIT ? OFFSET ?`, fq, lim, off)
		}
		if err != nil {
			return nil, err
		}
	}
	if tracks.Limit > 0 {
		lim, off := min(tracks.Limit, MaxLimit), max(tracks.Offset, 0)
		if fq == "" {
			res.Tracks, err = s.ListTracks(ctx, TrackFilter{Limit: lim, Offset: off})
		} else {
			res.Tracks, err = s.queryTracks(ctx, `SELECT `+trackCols+listedFrom+`
				JOIN (SELECT rowid, rank FROM track_fts WHERE track_fts MATCH ?) f ON f.rowid = t.id
				ORDER BY f.rank LIMIT ? OFFSET ?`, fq, lim, off)
		}
		if err != nil {
			return nil, err
		}
	}
	return res, nil
}

// GenreByName returns the genre with this name, ignoring case.
func (s *Service) GenreByName(ctx context.Context, name string) (*Genre, error) {
	var id int64
	err := s.queryRow(ctx, `SELECT id FROM genre WHERE name = ? COLLATE NOCASE`, name).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("genre %q: %w", name, ErrNotFound)
	}
	if err != nil {
		return nil, err
	}
	return s.Genre(ctx, id)
}

// ArtworkFor returns the artwork id shown for a track, album or artist.
func (s *Service) ArtworkFor(ctx context.Context, k Kind, id int64) (int64, error) {
	var q string
	switch k {
	case KindTrack:
		q = `SELECT IFNULL(t.artwork_id, a.artwork_id) FROM visible_track t LEFT JOIN album a ON a.id = t.album_id WHERE t.id = ?`
	case KindAlbum:
		q = `SELECT artwork_id FROM visible_album WHERE id = ?`
	case KindArtist:
		q = `SELECT a.artwork_id FROM album_artist aa JOIN visible_album a ON a.id = aa.album_id
			WHERE aa.artist_id = ? AND a.artwork_id IS NOT NULL ORDER BY a.year DESC LIMIT 1`
	default:
		return 0, fmt.Errorf("kind %q: %w", k, ErrInvalid)
	}
	var art sql.NullInt64
	err := s.queryRow(ctx, q, id).Scan(&art)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	if !art.Valid {
		return 0, fmt.Errorf("artwork for %s %d: %w", k, id, ErrNotFound)
	}
	return art.Int64, nil
}

// MostPlayedTracks returns the tracks played most often, most played first.
func (s *Service) MostPlayedTracks(ctx context.Context, limit int) ([]Track, error) {
	return s.queryTracks(ctx, `SELECT `+trackCols+trackFrom+` WHERE tst.play_count > 0
		ORDER BY tst.play_count DESC, tst.last_played DESC LIMIT ?`, clampLimit(limit, 20))
}

// Play is one entry in the play history.
type Play struct {
	ID       int64  `json:"id"`
	PlayedAt int64  `json:"playedAt"`
	DeviceID string `json:"deviceId,omitempty"`
	// Device is the player's name, when the player is known.
	Device string `json:"device,omitempty"`
	Track  Track  `json:"track"`
}

// History lists plays, most recent first.
func (s *Service) History(ctx context.Context, limit int, cursor string) (Page[Play], error) {
	offset, err := DecodeCursor(cursor)
	if err != nil {
		return Page[Play]{}, err
	}
	limit = clampLimit(limit, 50)
	var total int
	if err := s.queryRow(ctx, `SELECT COUNT(*) FROM play_history h JOIN visible_track t ON t.id = h.track_id`).
		Scan(&total); err != nil {
		return Page[Play]{}, err
	}
	rows, err := s.query(ctx, `SELECT h.id, h.played_at, IFNULL(h.device_id, ''), IFNULL(d.name, ''), `+
		trackCols+trackFrom+` JOIN play_history h ON h.track_id = t.id LEFT JOIN device d ON d.id = h.device_id
		ORDER BY h.played_at DESC, h.id DESC LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return Page[Play]{}, err
	}
	defer rows.Close()
	items := []Play{}
	for rows.Next() {
		var p Play
		t, err := scanTrack(prefixScanner{rows, []any{&p.ID, &p.PlayedAt, &p.DeviceID, &p.Device}})
		if err != nil {
			return Page[Play]{}, err
		}
		p.Track = t
		items = append(items, p)
	}
	if err := rows.Err(); err != nil {
		return Page[Play]{}, err
	}
	return Page[Play]{Items: items, Total: total, Next: nextCursor(offset, len(items), total)}, nil
}

// prefixScanner scans leading columns into head before handing the rest to a row scanner.
type prefixScanner struct {
	sc   interface{ Scan(...any) error }
	head []any
}

func (p prefixScanner) Scan(dest ...any) error {
	return p.sc.Scan(append(append([]any{}, p.head...), dest...)...)
}
