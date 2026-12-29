package library

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
)

type folderKey struct{}

// InFolder returns a context whose library reads see only the tracks of one music
// folder, and the albums and artists that have tracks there. Counts, stats and
// details read with it are limited to that folder too. Writes are not affected.
func InFolder(ctx context.Context, rootID int64) context.Context {
	return context.WithValue(ctx, folderKey{}, rootID)
}

// scoped rewrites q so that the visible_* and listed_track views only show the folder set with
// InFolder, and an album's stored track count, disc count and duration (albumCols)
// count only that folder's tracks. A copy is listed when the better one is in another
// folder. The root id is an integer, so formatting it
// into the SQL is safe. strings.Replacer makes a single pass, so the views named
// in the replacements are not replaced again.
func scoped(ctx context.Context, q string) string {
	id, ok := ctx.Value(folderKey{}).(int64)
	if !ok {
		return q
	}
	n := strconv.FormatInt(id, 10)
	inRoot := `(SELECT vt.id, vt.album_id FROM visible_track vt WHERE vt.root_id = ` + n + `)`
	albumTracks := ` FROM visible_track ct WHERE ct.album_id = a.id AND ct.copy_level < 2 AND ct.root_id = ` + n + `)`
	return strings.NewReplacer(
		"a.track_count", `(SELECT COUNT(*)`+albumTracks,
		"a.disc_count", `(SELECT MAX(1, IFNULL(MAX(ct.disc_no), 1))`+albumTracks,
		"a.duration_ms", `(SELECT IFNULL(SUM(ct.duration_ms), 0)`+albumTracks,
		"visible_track", `(SELECT * FROM visible_track WHERE root_id = `+n+`)`,
		"listed_track", `(SELECT * FROM visible_track WHERE copy_level < 2 AND root_id = `+n+`)`,
		"visible_album", `(SELECT * FROM visible_album WHERE id IN (SELECT album_id FROM `+inRoot+`))`,
		"visible_artist", `(SELECT * FROM visible_artist WHERE id IN (SELECT ta.artist_id FROM track_artist ta
			JOIN `+inRoot+` ft ON ft.id = ta.track_id) OR id IN (SELECT aa.artist_id FROM album_artist aa
			JOIN `+inRoot+` ft ON ft.album_id = aa.album_id))`,
	).Replace(q)
}

func (s *Service) query(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	return s.db.R.QueryContext(ctx, scoped(ctx, q), args...)
}

func (s *Service) queryRow(ctx context.Context, q string, args ...any) *sql.Row {
	return s.db.R.QueryRowContext(ctx, scoped(ctx, q), args...)
}
