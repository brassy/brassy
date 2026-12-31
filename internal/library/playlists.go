package library

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/brassy/brassy/internal/store"
	"github.com/brassy/brassy/internal/zipfs"
)

// MaxPlaylistTracks caps a playlist's length.
const MaxPlaylistTracks = 10000

const playlistCols = `p.id, p.name, IFNULL(p.comment, ''), p.source_path IS NOT NULL, p.created_at, p.updated_at,
	(SELECT COUNT(*) FROM playlist_item i JOIN visible_track t ON t.id = i.track_id WHERE i.playlist_id = p.id),
	(SELECT IFNULL(SUM(t.duration_ms), 0) FROM playlist_item i JOIN visible_track t ON t.id = i.track_id
	  WHERE i.playlist_id = p.id),
	(SELECT IFNULL(t.artwork_id, a.artwork_id) FROM playlist_item i JOIN visible_track t ON t.id = i.track_id
	  LEFT JOIN album a ON a.id = t.album_id WHERE i.playlist_id = p.id ORDER BY i.position LIMIT 1),
	IFNULL((SELECT substr(w.hash, 1, 12) FROM artwork w WHERE w.id = (SELECT IFNULL(t.artwork_id, a.artwork_id)
	  FROM playlist_item i JOIN visible_track t ON t.id = i.track_id LEFT JOIN album a ON a.id = t.album_id
	  WHERE i.playlist_id = p.id ORDER BY i.position LIMIT 1)), '')`

func scanPlaylist(sc interface{ Scan(...any) error }) (PlaylistSummary, error) {
	var p PlaylistSummary
	var art sql.NullInt64
	var version string
	err := sc.Scan(&p.ID, &p.Name, &p.Comment, &p.ReadOnly, &p.CreatedAt, &p.UpdatedAt, &p.TrackCount,
		&p.DurationMS, &art, &version)
	if art.Valid {
		p.Artwork = &Artwork{ID: art.Int64, Version: version}
	}
	return p, err
}

// Playlists lists playlists by name.
func (s *Service) Playlists(ctx context.Context) ([]PlaylistSummary, error) {
	rows, err := s.query(ctx, `SELECT `+playlistCols+` FROM playlist p ORDER BY p.name COLLATE NOCASE, p.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PlaylistSummary{}
	for rows.Next() {
		p, err := scanPlaylist(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Playlist returns a playlist with its tracks.
func (s *Service) Playlist(ctx context.Context, id int64) (*Playlist, error) {
	sum, err := scanPlaylist(s.queryRow(ctx, `SELECT `+playlistCols+` FROM playlist p WHERE p.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("playlist %d: %w", id, ErrNotFound)
	}
	if err != nil {
		return nil, err
	}
	tracks, err := s.PlaylistTracks(ctx, id)
	if err != nil {
		return nil, err
	}
	return &Playlist{PlaylistSummary: sum, Tracks: tracks}, nil
}

// PlaylistTracks returns a playlist's tracks in order. A track can appear more than once.
func (s *Service) PlaylistTracks(ctx context.Context, id int64) ([]Track, error) {
	return s.queryTracks(ctx, `SELECT `+trackCols+trackFrom+` JOIN playlist_item i ON i.track_id = t.id
		WHERE i.playlist_id = ? ORDER BY i.position`, id)
}

// CreatePlaylist creates a playlist with the given tracks.
func (s *Service) CreatePlaylist(ctx context.Context, name, comment string, trackIDs []int64) (*Playlist, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("%w: a playlist needs a name", ErrInvalid)
	}
	var id int64
	err := s.db.InTx(ctx, func(tx *sql.Tx) error {
		if err := checkTracks(ctx, tx, trackIDs, 0); err != nil {
			return err
		}
		now := time.Now().Unix()
		if err := tx.QueryRowContext(ctx, `INSERT INTO playlist(name, comment, created_at, updated_at)
			VALUES (?, ?, ?, ?) RETURNING id`, name, nullIfEmpty(comment), now, now).Scan(&id); err != nil {
			return err
		}
		return WritePlaylistItems(ctx, tx, id, trackIDs)
	})
	if err != nil {
		return nil, err
	}
	return s.Playlist(ctx, id)
}

// PlaylistPatch changes a playlist's name or comment; nil fields are left alone.
type PlaylistPatch struct {
	Name    *string
	Comment *string
}

// UpdatePlaylist renames a playlist or changes its comment.
func (s *Service) UpdatePlaylist(ctx context.Context, id int64, p PlaylistPatch) (*Playlist, error) {
	err := s.editPlaylist(ctx, id, func(tx *sql.Tx, _ *playlistEntries) (bool, error) {
		if p.Name != nil {
			name := strings.TrimSpace(*p.Name)
			if name == "" {
				return false, fmt.Errorf("%w: a playlist needs a name", ErrInvalid)
			}
			if _, err := tx.ExecContext(ctx, `UPDATE playlist SET name = ? WHERE id = ?`, name, id); err != nil {
				return false, err
			}
		}
		if p.Comment != nil {
			if _, err := tx.ExecContext(ctx, `UPDATE playlist SET comment = ? WHERE id = ?`,
				nullIfEmpty(*p.Comment), id); err != nil {
				return false, err
			}
		}
		return false, nil
	})
	if err != nil {
		return nil, err
	}
	return s.Playlist(ctx, id)
}

// DeletePlaylist deletes a playlist.
func (s *Service) DeletePlaylist(ctx context.Context, id int64) error {
	return s.db.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := playlistItems(ctx, tx, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM playlist WHERE id = ?`, id); err != nil {
			return err
		}
		_, err := store.BumpSystemUpdateID(ctx, tx)
		return err
	})
}

// AddPlaylistTracks inserts tracks before position, or appends them when position
// is negative or past the end. Positions count only the entries a listing shows.
func (s *Service) AddPlaylistTracks(ctx context.Context, id int64, trackIDs []int64, position int) (*Playlist, error) {
	if len(trackIDs) == 0 {
		return nil, fmt.Errorf("%w: no tracks to add", ErrInvalid)
	}
	err := s.editPlaylist(ctx, id, func(tx *sql.Tx, e *playlistEntries) (bool, error) {
		if err := checkTracks(ctx, tx, trackIDs, e.stored()); err != nil {
			return false, err
		}
		if position < 0 || position > len(e.visible) {
			position = len(e.visible)
		}
		e.insert(position, trackIDs)
		return true, nil
	})
	if err != nil {
		return nil, err
	}
	return s.Playlist(ctx, id)
}

// SetPlaylistTracks replaces a playlist's tracks. Entries of switched-off music
// folders, which the client never saw, are kept after the new list.
func (s *Service) SetPlaylistTracks(ctx context.Context, id int64, trackIDs []int64) (*Playlist, error) {
	err := s.editPlaylist(ctx, id, func(tx *sql.Tx, e *playlistEntries) (bool, error) {
		hidden := e.hidden()
		if err := checkTracks(ctx, tx, trackIDs, len(hidden)); err != nil {
			return false, err
		}
		*e = playlistEntries{visible: append([]int64{}, trackIDs...), after: make([][]int64, len(trackIDs))}
		e.appendHidden(hidden)
		return true, nil
	})
	if err != nil {
		return nil, err
	}
	return s.Playlist(ctx, id)
}

// RemovePlaylistItems removes the entries at the given positions, which count
// only the entries a listing shows.
func (s *Service) RemovePlaylistItems(ctx context.Context, id int64, positions []int) (*Playlist, error) {
	err := s.editPlaylist(ctx, id, func(_ *sql.Tx, e *playlistEntries) (bool, error) {
		drop := map[int]bool{}
		for _, p := range positions {
			if p < 0 || p >= len(e.visible) {
				return false, fmt.Errorf("%w: no entry at position %d", ErrInvalid, p)
			}
			drop[p] = true
		}
		e.remove(drop)
		return true, nil
	})
	if err != nil {
		return nil, err
	}
	return s.Playlist(ctx, id)
}

// MovePlaylistItem moves the entry at from so that it ends up at position to.
// Positions count only the entries a listing shows.
func (s *Service) MovePlaylistItem(ctx context.Context, id int64, from, to int) (*Playlist, error) {
	err := s.editPlaylist(ctx, id, func(_ *sql.Tx, e *playlistEntries) (bool, error) {
		n := len(e.visible)
		if from < 0 || from >= n || to < 0 || to >= n {
			return false, fmt.Errorf("%w: positions must be between 0 and %d", ErrInvalid, n-1)
		}
		e.move(from, to)
		return true, nil
	})
	if err != nil {
		return nil, err
	}
	return s.Playlist(ctx, id)
}

// PlaylistM3U8 renders a playlist as an extended M3U file with absolute file paths.
// Tracks stored in zip archives are left out, since other players cannot open them;
// a comment at the top says how many. Entries of switched-off music folders are
// left out too, as in every listing.
func (s *Service) PlaylistM3U8(ctx context.Context, id int64) (name string, body []byte, err error) {
	if err := s.queryRow(ctx, `SELECT name FROM playlist WHERE id = ?`, id).Scan(&name); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil, fmt.Errorf("playlist %d: %w", id, ErrNotFound)
		}
		return "", nil, err
	}
	rows, err := s.query(ctx, `SELECT t.duration_ms, t.artist, t.title, t.path FROM playlist_item i
		JOIN visible_track t ON t.id = i.track_id WHERE i.playlist_id = ? ORDER BY i.position`, id)
	if err != nil {
		return "", nil, err
	}
	defer rows.Close()
	var entries bytes.Buffer
	archives := map[string]bool{} // archive path -> is a zip file
	skipped := 0
	for rows.Next() {
		var ms int64
		var artist, title, path string
		if err := rows.Scan(&ms, &artist, &title, &path); err != nil {
			return "", nil, err
		}
		if archive, _, ok := zipfs.Split(path); ok {
			isZip, seen := archives[archive]
			if !seen {
				st, err := os.Stat(archive)
				isZip = err == nil && st.Mode().IsRegular()
				archives[archive] = isZip
			}
			if isZip {
				skipped++
				continue
			}
		}
		fmt.Fprintf(&entries, "#EXTINF:%d,%s - %s\n%s\n", (ms+500)/1000, oneLine(artist), oneLine(title), path)
	}
	if err := rows.Err(); err != nil {
		return "", nil, err
	}
	var b bytes.Buffer
	b.WriteString("#EXTM3U\n")
	fmt.Fprintf(&b, "#PLAYLIST:%s\n", oneLine(name))
	switch skipped {
	case 0:
	case 1:
		b.WriteString("# 1 track is stored in a zip archive and was left out.\n")
	default:
		fmt.Fprintf(&b, "# %d tracks are stored in zip archives and were left out.\n", skipped)
	}
	b.Write(entries.Bytes())
	return name, b.Bytes(), nil
}

// editPlaylist runs fn on a user playlist's entries inside a transaction and, when
// fn reports a change, writes them back. It refuses read-only playlists.
func (s *Service) editPlaylist(
	ctx context.Context,
	id int64,
	fn func(tx *sql.Tx, e *playlistEntries) (bool, error),
) error {
	return s.db.InTx(ctx, func(tx *sql.Tx) error {
		e, err := playlistItems(ctx, tx, id)
		if err != nil {
			return err
		}
		changed, err := fn(tx, e)
		if err != nil {
			return err
		}
		if changed {
			if err := WritePlaylistItems(ctx, tx, id, e.flatten()); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(
			ctx,
			`UPDATE playlist SET updated_at = ? WHERE id = ?`,
			time.Now().Unix(),
			id,
		); err != nil {
			return err
		}
		_, err = store.BumpSystemUpdateID(ctx, tx)
		return err
	})
}

// playlistEntries holds a user playlist's stored entries, split into the visible
// ones, which listings show and API positions count, and the hidden ones of
// switched-off music folders. A hidden entry stays after the visible entry that
// came before it in the stored order, and moves with it.
type playlistEntries struct {
	lead    []int64   // hidden entries before every visible one
	visible []int64   // visible entries in order
	after   [][]int64 // after[i]: hidden entries following visible[i]
}

// stored returns the number of stored entries, hidden ones included.
func (e *playlistEntries) stored() int {
	n := len(e.lead) + len(e.visible)
	for _, h := range e.after {
		n += len(h)
	}
	return n
}

// hidden returns the hidden entries in stored order.
func (e *playlistEntries) hidden() []int64 {
	out := append([]int64{}, e.lead...)
	for _, h := range e.after {
		out = append(out, h...)
	}
	return out
}

// appendHidden puts hidden entries after every visible one.
func (e *playlistEntries) appendHidden(ids []int64) {
	if len(e.visible) == 0 {
		e.lead = append(e.lead, ids...)
		return
	}
	last := len(e.after) - 1
	e.after[last] = append(e.after[last], ids...)
}

// insert puts visible entries before visible position pos.
func (e *playlistEntries) insert(pos int, ids []int64) {
	e.visible = append(e.visible[:pos], append(append([]int64{}, ids...), e.visible[pos:]...)...)
	e.after = append(e.after[:pos], append(make([][]int64, len(ids)), e.after[pos:]...)...)
}

// remove drops the visible entries at the given positions. The hidden entries
// after a dropped one move to the visible entry kept before it.
func (e *playlistEntries) remove(drop map[int]bool) {
	visible := make([]int64, 0, len(e.visible))
	after := make([][]int64, 0, len(e.after))
	for i, t := range e.visible {
		switch {
		case !drop[i]:
			visible = append(visible, t)
			after = append(after, e.after[i])
		case len(after) == 0:
			e.lead = append(e.lead, e.after[i]...)
		default:
			after[len(after)-1] = append(after[len(after)-1], e.after[i]...)
		}
	}
	e.visible, e.after = visible, after
}

// move moves the visible entry at from, with the hidden entries after it, to to.
func (e *playlistEntries) move(from, to int) {
	t, h := e.visible[from], e.after[from]
	e.visible = append(e.visible[:from], e.visible[from+1:]...)
	e.after = append(e.after[:from], e.after[from+1:]...)
	e.visible = append(e.visible[:to], append([]int64{t}, e.visible[to:]...)...)
	e.after = append(e.after[:to], append([][]int64{h}, e.after[to:]...)...)
}

// flatten returns every stored entry in order.
func (e *playlistEntries) flatten() []int64 {
	out := make([]int64, 0, e.stored())
	out = append(out, e.lead...)
	for i, t := range e.visible {
		out = append(out, t)
		out = append(out, e.after[i]...)
	}
	return out
}

// playlistItems returns a user playlist's entries.
func playlistItems(ctx context.Context, tx *sql.Tx, id int64) (*playlistEntries, error) {
	var readOnly bool
	err := tx.QueryRowContext(ctx, `SELECT source_path IS NOT NULL FROM playlist WHERE id = ?`, id).Scan(&readOnly)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("playlist %d: %w", id, ErrNotFound)
	}
	if err != nil {
		return nil, err
	}
	if readOnly {
		return nil, fmt.Errorf("playlist %d is imported from an m3u file: %w", id, ErrReadOnly)
	}
	rows, err := tx.QueryContext(ctx, `SELECT i.track_id, v.id IS NOT NULL FROM playlist_item i
		LEFT JOIN visible_track v ON v.id = i.track_id WHERE i.playlist_id = ? ORDER BY i.position`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	e := &playlistEntries{}
	for rows.Next() {
		var t int64
		var visible bool
		if err := rows.Scan(&t, &visible); err != nil {
			return nil, err
		}
		switch {
		case visible:
			e.visible = append(e.visible, t)
			e.after = append(e.after, nil)
		case len(e.visible) == 0:
			e.lead = append(e.lead, t)
		default:
			e.after[len(e.after)-1] = append(e.after[len(e.after)-1], t)
		}
	}
	return e, rows.Err()
}

// WritePlaylistItems replaces a playlist's entries.
func WritePlaylistItems(ctx context.Context, tx *sql.Tx, id int64, trackIDs []int64) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM playlist_item WHERE playlist_id = ?`, id); err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO playlist_item(playlist_id, position, track_id) VALUES (?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for i, t := range trackIDs {
		if _, err := stmt.ExecContext(ctx, id, i, t); err != nil {
			return err
		}
	}
	return nil
}

// checkTracks verifies that every track exists and is visible (not in a
// switched-off music folder), and that the playlist stays within
// MaxPlaylistTracks after adding them to have entries.
func checkTracks(ctx context.Context, tx *sql.Tx, trackIDs []int64, have int) error {
	if have+len(trackIDs) > MaxPlaylistTracks {
		return fmt.Errorf("%w: a playlist holds at most %d tracks", ErrInvalid, MaxPlaylistTracks)
	}
	seen := map[int64]bool{}
	for _, t := range trackIDs {
		if seen[t] {
			continue
		}
		seen[t] = true
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM visible_track WHERE id = ?`, t).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("%w: no track %d", ErrInvalid, t)
		}
	}
	return nil
}

func nullIfEmpty(s string) any {
	if s = strings.TrimSpace(s); s == "" {
		return nil
	}
	return s
}

// oneLine keeps an m3u field on one line.
func oneLine(s string) string {
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool { return r == '\n' || r == '\r' }), " ")
}
