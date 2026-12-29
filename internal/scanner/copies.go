package scanner

import (
	"cmp"
	"context"
	"database/sql"
	"slices"

	"github.com/brassy/brassy/internal/library"
	"github.com/brassy/brassy/internal/store"
)

// copyTolerance is how far apart two formats of one track may be in length: encoders pad.
const copyTolerance = 3000 // ms

type albumTrack struct {
	id, duration int64
	disc, no     int
	title        string
	set          trackSet
	format       formatInfo
	stored       int // track.copy_level
}

// track.copy_level: where the better format is.
const (
	notCopy = iota
	copyOfOtherRoot
	copyInRoot
)

// trackSet is one format of an album in one folder. Whole sets are ranked, so that an album
// isn't listed as a mix of two formats whose bitrates vary from track to track.
type trackSet struct {
	root  int64
	dir   string
	codec string
}

type setQuality struct {
	lossless        bool
	resolution      int
	bitrate, tracks int
}

// markCopies marks the album's tracks that it also has in a better format. Only visible tracks
// count, so switching off the folder with the better one brings the copy back.
func markCopies(ctx context.Context, tx *sql.Tx, albumID int64) error {
	tracks, err := albumTracks(ctx, tx, albumID)
	if err != nil {
		return err
	}
	levels := copyLevels(tracks)
	for _, t := range tracks {
		if levels[t.id] == t.stored {
			continue
		}
		if _, err := tx.ExecContext(
			ctx,
			`UPDATE track SET copy_level = ? WHERE id = ?`,
			levels[t.id],
			t.id,
		); err != nil {
			return err
		}
	}
	return nil
}

func copyLevels(tracks []albumTrack) map[int64]int {
	levels := map[int64]int{}
	for _, id := range findCopies(tracks) {
		levels[id] = copyOfOtherRoot
	}
	byRoot := map[int64][]albumTrack{}
	for _, t := range tracks {
		byRoot[t.set.root] = append(byRoot[t.set.root], t)
	}
	for _, ts := range byRoot {
		for _, id := range findCopies(ts) {
			if levels[id] != notCopy {
				levels[id] = copyInRoot
			}
		}
	}
	return levels
}

func albumTracks(ctx context.Context, tx *sql.Tx, albumID int64) ([]albumTrack, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, duration_ms, IFNULL(disc_no, 1), IFNULL(track_no, 0), title,
		root_id, rel_dir, codec, IFNULL(bit_depth, 0), IFNULL(sample_rate, 0), IFNULL(bitrate, 0), lossless, copy_level
		FROM visible_track WHERE album_id = ? ORDER BY path`, albumID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []albumTrack
	for rows.Next() {
		var t albumTrack
		f := &t.format
		if err := rows.Scan(&t.id, &t.duration, &t.disc, &t.no, &t.title, &t.set.root, &t.set.dir, &t.set.codec,
			&f.bitDepth, &f.sampleRate, &f.bitrate, &f.lossless, &t.stored); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// findCopies returns the ids of the tracks that are also in a better set.
func findCopies(tracks []albumTrack) []int64 {
	tracks = slices.Clone(tracks)
	quality := map[trackSet]setQuality{}
	for _, t := range tracks {
		q := quality[t.set]
		q.lossless = q.lossless || t.format.lossless
		q.resolution = max(q.resolution, t.format.bitDepth*t.format.sampleRate)
		q.bitrate += t.format.bitrate
		q.tracks++
		quality[t.set] = q
	}
	slices.SortStableFunc(tracks, func(a, b albumTrack) int {
		return cmp.Or(
			compareSets(a.set, b.set, quality),
			cmp.Compare(a.set.root, b.set.root),
			cmp.Compare(a.set.dir, b.set.dir),
			cmp.Compare(a.set.codec, b.set.codec),
		)
	})
	type key struct {
		disc, no int
		title    string
	}
	listed := map[key][]albumTrack{}
	var copies []int64
	for _, t := range tracks {
		if t.no == 0 {
			continue
		}
		k := key{max(t.disc, 1), t.no, library.NameKey(t.title)}
		if slices.ContainsFunc(listed[k], func(o albumTrack) bool {
			return o.set != t.set && max(o.duration-t.duration, t.duration-o.duration) <= copyTolerance
		}) {
			copies = append(copies, t.id)
		} else {
			listed[k] = append(listed[k], t)
		}
	}
	return copies
}

// compareSets orders the better set first: lossless, then resolution or average bitrate, then
// FLAC, which players support most widely.
func compareSets(a, b trackSet, quality map[trackSet]setQuality) int {
	qa, qb := quality[a], quality[b]
	if qa.lossless != qb.lossless {
		if qa.lossless {
			return -1
		}
		return 1
	}
	if !qa.lossless {
		return cmp.Compare(qb.bitrate/qb.tracks, qa.bitrate/qa.tracks)
	}
	flac := func(s trackSet) int {
		if s.codec == "flac" {
			return 0
		}
		return 1
	}
	return cmp.Or(cmp.Compare(qb.resolution, qa.resolution), cmp.Compare(flac(a), flac(b)))
}

// refreshLibrary recomputes every album once after a migration that asks for it. A normal scan
// leaves albums whose files haven't changed alone.
func (s *Scanner) refreshLibrary(ctx context.Context) (bool, error) {
	var pending bool
	if err := s.db.R.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM kv WHERE key = ?)`, store.KeyLibraryRefresh).
		Scan(&pending); err != nil || !pending {
		return false, err
	}
	err := s.db.InTx(ctx, func(tx *sql.Tx) error {
		if err := finalize(ctx, tx, nil); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM kv WHERE key = ?`, store.KeyLibraryRefresh)
		return err
	})
	return err == nil, err
}
