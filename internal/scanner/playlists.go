package scanner

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"

	"github.com/brassy/brassy/internal/library"
	"github.com/brassy/brassy/internal/store"
)

// Playlist files in the music folders are imported read-only (DATA_MODEL.md,
// "Playlists"). Their entries are matched to scanned tracks by path. Album
// playlists, whose entries all sit in the playlist's own folder (rippers write one
// per album), are skipped: they only repeat the album.

// maxPlaylistFileBytes bounds how much of a playlist file is read.
const maxPlaylistFileBytes = 4 << 20

// isPlaylistFile reports whether name is an M3U playlist.
func isPlaylistFile(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".m3u", ".m3u8":
		return true
	}
	return false
}

// playlistFile is a parsed playlist file: its name and its entries as cleaned
// absolute paths, in order.
type playlistFile struct {
	name    string
	entries []string
}

// parsePlaylistFile reads an M3U or extended M3U file. Relative entries are resolved
// against the file's folder; file:// URLs are accepted, other URLs are skipped.
// Files that are not valid UTF-8 are read as Windows-1252, the usual encoding of
// .m3u files written by older software.
func parsePlaylistFile(path string, data []byte) playlistFile {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if !utf8.Valid(data) {
		if dec, err := charmap.Windows1252.NewDecoder().Bytes(data); err == nil {
			data = dec
		}
	}
	base := filepath.Base(path)
	pl := playlistFile{name: strings.TrimSuffix(base, filepath.Ext(base))}
	dir := filepath.Dir(path)
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64<<10), 64<<10)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case line == "":
		case strings.HasPrefix(line, "#PLAYLIST:"):
			if n := strings.TrimSpace(strings.TrimPrefix(line, "#PLAYLIST:")); n != "" {
				pl.name = n
			}
		case strings.HasPrefix(line, "#"):
		default:
			if p, ok := resolveEntry(dir, line); ok {
				pl.entries = append(pl.entries, p)
			}
		}
	}
	return pl
}

// albumPlaylist reports whether every entry of a playlist file is in its own folder,
// or in a disc folder (CD1, Disc 2, ...) right below it.
func albumPlaylist(path string, pl playlistFile) bool {
	dir := filepath.Dir(path)
	for _, e := range pl.entries {
		d := filepath.Dir(e)
		if d != dir && (filepath.Dir(d) != dir || !discDirRe.MatchString(filepath.Base(d))) {
			return false
		}
	}
	return true // an empty playlist file has nothing to import either
}

func resolveEntry(dir, entry string) (string, bool) {
	if u, err := url.Parse(entry); err == nil && len(u.Scheme) > 1 {
		if !strings.EqualFold(u.Scheme, "file") {
			return "", false // a stream URL
		}
		entry = u.Path
	} else if filepath.Separator == '/' {
		entry = strings.ReplaceAll(entry, `\`, "/") // written on Windows
	}
	if !filepath.IsAbs(entry) {
		entry = filepath.Join(dir, entry)
	}
	return normPath(filepath.Clean(entry)), true
}

// importPlaylists syncs the playlist files found while scanning dirs with the
// database: new files are added, changed ones rewritten, and playlists whose file
// is gone from those folders removed. Playlists in keep, the paths that could not be read
// and the music folders inside the scanned one, are kept. It reports whether anything changed.
func (s *Scanner) importPlaylists(ctx context.Context, dirs, files, keep []string) (bool, error) {
	existing, err := s.importedPlaylists(ctx, dirs)
	if err != nil {
		return false, err
	}
	changed := false
	err = s.db.InTx(ctx, func(tx *sql.Tx) error {
		now := time.Now().Unix()
		for _, f := range files {
			wrote, err := s.importPlaylist(ctx, tx, f, existing, now)
			if err != nil {
				return err
			}
			changed = changed || wrote
		}
		for p, gone := range existing {
			if under(p, keep) {
				continue
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM playlist WHERE id = ?`, gone.id); err != nil {
				return err
			}
			changed = true
		}
		if changed {
			_, err := store.BumpSystemUpdateID(ctx, tx)
			return err
		}
		return nil
	})
	return changed, err
}

// importPlaylist writes f's playlist if it changed, and takes f out of existing,
// leaving there only the playlists to remove. A file that can't be read keeps its
// playlist as it is.
func (s *Scanner) importPlaylist(
	ctx context.Context, tx *sql.Tx, f string, existing map[string]*importedPlaylist, now int64,
) (bool, error) {
	np := normPath(f)
	data, err := readHead(f, maxPlaylistFileBytes)
	if err != nil {
		s.addError(f, err)
		delete(existing, np)
		return false, nil
	}
	pl := parsePlaylistFile(np, data)
	if albumPlaylist(np, pl) {
		s.log.Debug().Str("path", np).Msg("skipping album playlist")
		return false, nil // an earlier import of it, if any, is removed by the caller
	}
	ids, err := trackIDsByPath(ctx, tx, pl.entries)
	if err != nil {
		return false, err
	}
	if len(ids) < len(pl.entries) {
		s.log.Debug().Str("path", np).Int("entries", len(pl.entries)).Int("matched", len(ids)).
			Msg("playlist entries without a scanned track")
	}
	old, ok := existing[np]
	delete(existing, np)
	if ok && old.name == pl.name && slices.Equal(old.tracks, ids) {
		return false, nil
	}
	var id int64
	if ok {
		id = old.id
		if _, err := tx.ExecContext(ctx, `UPDATE playlist SET name = ?, updated_at = ? WHERE id = ?`,
			pl.name, now, id); err != nil {
			return false, err
		}
	} else if err := tx.QueryRowContext(ctx, `INSERT INTO playlist(name, source_path, created_at, updated_at)
		VALUES (?, ?, ?, ?) RETURNING id`, pl.name, np, now, now).Scan(&id); err != nil {
		return false, err
	}
	return true, library.WritePlaylistItems(ctx, tx, id, ids)
}

// removeStrayPlaylists deletes the imported playlists that are in no music folder, and reports
// whether there were any.
func removeStrayPlaylists(ctx context.Context, tx *sql.Tx) (bool, error) {
	const sep = string(filepath.Separator)
	res, err := tx.ExecContext(ctx, `DELETE FROM playlist WHERE source_path IS NOT NULL AND NOT EXISTS (
		SELECT 1 FROM library_root r WHERE source_path >= rtrim(r.path, ?) || ? AND source_path < rtrim(r.path, ?) || ?)`,
		sep, sep, sep, string(rune(filepath.Separator+1)))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

type importedPlaylist struct {
	id     int64
	name   string
	tracks []int64
}

// importedPlaylists returns the playlists imported from files under dirs, by file path.
func (s *Scanner) importedPlaylists(ctx context.Context, dirs []string) (map[string]*importedPlaylist, error) {
	out := map[string]*importedPlaylist{}
	for _, d := range dirs {
		d = normPath(filepath.Clean(d))
		lo := d + string(filepath.Separator)
		hi := d + string(rune(filepath.Separator+1))
		rows, err := s.db.R.QueryContext(ctx, `SELECT p.id, p.name, p.source_path, i.track_id FROM playlist p
			LEFT JOIN playlist_item i ON i.playlist_id = p.id
			WHERE p.source_path >= ? AND p.source_path < ? ORDER BY p.id, i.position`, lo, hi)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int64
			var name, path string
			var track sql.NullInt64
			if err := rows.Scan(&id, &name, &path, &track); err != nil {
				rows.Close()
				return nil, err
			}
			p := out[path]
			if p == nil {
				p = &importedPlaylist{id: id, name: name}
				out[path] = p
			}
			if track.Valid {
				p.tracks = append(p.tracks, track.Int64)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// trackIDsByPath maps paths to track IDs in order, leaving out paths without a track.
func trackIDsByPath(ctx context.Context, tx *sql.Tx, paths []string) ([]int64, error) {
	ids := make([]int64, 0, len(paths))
	stmt, err := tx.PrepareContext(ctx, `SELECT id FROM track WHERE path = ?`)
	if err != nil {
		return nil, err
	}
	defer stmt.Close()
	for _, p := range paths {
		var id int64
		err := stmt.QueryRowContext(ctx, p).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, nil
}

func readHead(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var b bytes.Buffer
	_, err = b.ReadFrom(io.LimitReader(f, limit))
	return b.Bytes(), err
}
