// Package scanner walks the music folders, parses new and changed files and
// keeps the library tables in sync with the file system.
package scanner

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/rs/zerolog"
	"golang.org/x/text/unicode/norm"

	"github.com/brassy/brassy/internal/artwork"
	"github.com/brassy/brassy/internal/events"
	"github.com/brassy/brassy/internal/scanner/meta"
	"github.com/brassy/brassy/internal/store"
	"github.com/brassy/brassy/internal/zipfs"
)

// batchSize is the number of tracks written per transaction.
const batchSize = 500

// Options tune the scanner.
type Options struct {
	Workers             int
	SplitAlbumsByFolder bool
	// ArtistSeparators split artist tags into several artists, e.g. "; " or " feat. ".
	ArtistSeparators []string
}

// Root is a library root folder.
type Root struct {
	ID      int64  `json:"id"`
	Path    string `json:"path"`
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
	// Available is false while the folder is missing, or empty although the library has
	// tracks or playlists from it, as with an unmounted drive or network share.
	Available bool `json:"available"`
}

// ScanError records a file that could not be parsed.
type ScanError struct {
	Path  string `json:"path"`
	Error string `json:"error"`
}

// Status is the scanner's progress, as returned by GET /api/v1/scan.
type Status struct {
	Running    bool        `json:"running"`
	Full       bool        `json:"full"`
	Scanned    int         `json:"scanned"`
	Total      int         `json:"total"`
	Current    string      `json:"current"`
	Added      int         `json:"added"`
	Updated    int         `json:"updated"`
	Removed    int         `json:"removed"`
	Errors     []ScanError `json:"errors"`
	StartedAt  *time.Time  `json:"startedAt,omitempty"`
	FinishedAt *time.Time  `json:"finishedAt,omitempty"`
}

// Scanner keeps the library in sync with the music folders.
type Scanner struct {
	db   *store.DB
	art  *artwork.Service
	bus  *events.Bus
	log  zerolog.Logger
	opts Options

	// afterWalk, if set, runs after a root's walk and before missing files are pruned (tests only).
	afterWalk func()
	// readTags and prepareArt parse file contents; tests replace them.
	readTags   func(path string) (*meta.Info, error)
	prepareArt func(data []byte, mime string) *artwork.Image

	scanMu sync.Mutex // one scan at a time

	// rootsChanged tells Watch to re-read which roots to watch.
	rootsChanged chan struct{}
	// rootCheck is how often Watch checks for music folders that appeared or went.
	rootCheck time.Duration

	stMu         sync.RWMutex
	status       Status
	lastProgress time.Time
}

// New creates a scanner.
func New(db *store.DB, art *artwork.Service, bus *events.Bus, log zerolog.Logger, opts Options) *Scanner {
	if opts.Workers <= 0 {
		opts.Workers = runtime.GOMAXPROCS(0)
	}
	return &Scanner{
		db: db, art: art, bus: bus, log: log.With().Str("component", "scanner").Logger(), opts: opts,
		readTags: meta.ReadFile, prepareArt: artwork.Prepare,
		rootsChanged: make(chan struct{}, 1), rootCheck: defaultRootCheck,
	}
}

// Status returns a copy of the current progress.
func (s *Scanner) Status() Status {
	s.stMu.RLock()
	defer s.stMu.RUnlock()
	st := s.status
	st.Errors = append([]ScanError(nil), s.status.Errors...)
	return st
}

func (s *Scanner) updateStatus(fn func(st *Status), force bool) {
	s.stMu.Lock()
	fn(&s.status)
	publish := force || time.Since(s.lastProgress) > 250*time.Millisecond
	if publish {
		s.lastProgress = time.Now()
	}
	st := s.status
	s.stMu.Unlock()
	if publish && s.bus != nil {
		s.bus.Publish(events.Event{Type: events.ScanProgress, Key: events.ScanProgress, Data: map[string]any{
			"running": st.Running, "scanned": st.Scanned, "total": st.Total, "current": st.Current,
		}})
	}
}

// SyncRoots makes sure every directory in dirs has a library_root row. A directory that
// doesn't exist is registered anyway, with a warning: it may be a drive or share that isn't
// mounted yet. It shows as unavailable and keeps its tracks; Watch scans it once it is back.
func (s *Scanner) SyncRoots(ctx context.Context, dirs []string) error {
	for _, d := range dirs {
		_, err := s.AddRoot(ctx, d)
		if errors.Is(err, fs.ErrNotExist) {
			var abs string
			if abs, err = rootPath(d); err == nil {
				s.log.Warn().Str("dir", abs).Msg("music folder not found; its tracks are kept until it is back")
				_, err = s.insertRoot(ctx, abs)
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// AddRoot registers a music folder. Adding an existing folder returns it unchanged.
func (s *Scanner) AddRoot(ctx context.Context, dir string) (Root, error) {
	abs, err := rootPath(dir)
	if err != nil {
		return Root{}, err
	}
	st, err := os.Stat(abs)
	if err != nil {
		return Root{}, fmt.Errorf("music folder %s: %w", abs, err)
	}
	if !st.IsDir() {
		return Root{}, fmt.Errorf("music folder %s is not a directory", abs)
	}
	return s.insertRoot(ctx, abs)
}

// rootPath returns the absolute, cleaned and normalised form of a music folder path.
func rootPath(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	return normPath(filepath.Clean(abs)), nil
}

// insertRoot adds the library_root row for abs, or returns the existing one.
func (s *Scanner) insertRoot(ctx context.Context, abs string) (Root, error) {
	r := Root{Path: abs, Name: filepath.Base(abs), Enabled: true}
	err := s.db.W.QueryRowContext(ctx, `INSERT INTO library_root(path, name) VALUES(?, ?)
		ON CONFLICT(path) DO UPDATE SET path = excluded.path RETURNING id, name, enabled`, r.Path, r.Name).
		Scan(&r.ID, &r.Name, &r.Enabled)
	if err != nil {
		return Root{}, err
	}
	s.notifyRootsChanged()
	return r, nil
}

// RemoveRoot deletes a music folder and all its tracks and imported playlists from the library.
func (s *Scanner) RemoveRoot(ctx context.Context, id int64) error {
	s.scanMu.Lock()
	defer s.scanMu.Unlock()
	err := s.db.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(
			ctx,
			`DELETE FROM track_fts WHERE rowid IN (SELECT id FROM track WHERE root_id = ?)`,
			id,
		); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM library_root WHERE id = ?`, id); err != nil {
			return err
		}
		if _, err := removeStrayPlaylists(ctx, tx); err != nil {
			return err
		}
		return finalize(ctx, tx, nil)
	})
	if err == nil {
		s.publishChanged(ctx)
		s.notifyRootsChanged()
	}
	return err
}

// ErrRootNotFound is returned for an unknown music folder id.
var ErrRootNotFound = errors.New("no such music folder")

// SetRootEnabled switches a music folder on or off. A switched-off folder keeps its tracks
// but hides them, and the scanner and watcher skip it. changed is false when the folder
// already had that state; nothing is then written. The returned root has Available set.
// Switching a folder on doesn't scan it: the caller starts a scan.
func (s *Scanner) SetRootEnabled(ctx context.Context, id int64, enabled bool) (r Root, changed bool, err error) {
	var items int
	s.scanMu.Lock()
	err = s.db.InTx(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `SELECT r.id, r.path, r.name, r.enabled, `+rootItems+`
			FROM library_root r WHERE r.id = ?`, id).
			Scan(&r.ID, &r.Path, &r.Name, &r.Enabled, &items)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrRootNotFound
		}
		if err != nil || r.Enabled == enabled {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE library_root SET enabled = ? WHERE id = ?`, enabled, id); err != nil {
			return err
		}
		r.Enabled, changed = enabled, true
		return finalize(ctx, tx, nil)
	})
	s.scanMu.Unlock()
	if err != nil {
		return Root{}, false, err
	}
	if changed {
		s.publishChanged(ctx)
		s.notifyRootsChanged()
	}
	r.Available = rootAvailable(r.Path, items)
	return r, changed, nil
}

// notifyRootsChanged tells Watch that roots were added, removed or switched.
func (s *Scanner) notifyRootsChanged() {
	select {
	case s.rootsChanged <- struct{}{}:
	default: // a change is already pending; Watch reads every root anyway
	}
}

// Roots lists the library roots. It reads the database only; Available is not set.
func (s *Scanner) Roots(ctx context.Context) ([]Root, error) {
	roots, _, err := s.rootsWithCounts(ctx)
	return roots, err
}

// RootsWithAvailability lists the library roots with Available set. It probes the file
// system, which can block on an unreachable network share, so use it only where the
// answer is shown.
func (s *Scanner) RootsWithAvailability(ctx context.Context) ([]Root, error) {
	roots, counts, err := s.rootsWithCounts(ctx)
	if err != nil {
		return nil, err
	}
	for i := range roots {
		roots[i].Available = rootAvailable(roots[i].Path, counts[i])
	}
	return roots, nil
}

// rootItems counts the tracks of library_root r and the playlists imported from files in it.
// The range on source_path is every path inside the folder, as in importedPlaylists.
const rootItems = `((SELECT COUNT(*) FROM track t WHERE t.root_id = r.id) +
	(SELECT COUNT(*) FROM playlist p WHERE p.source_path >= r.path || '` + string(filepath.Separator) + `'
		AND p.source_path < r.path || '` + string(rune(filepath.Separator+1)) + `'))`

// rootsWithCounts lists the library roots, and how many tracks and imported playlists each has.
func (s *Scanner) rootsWithCounts(ctx context.Context) ([]Root, []int, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT r.id, r.path, r.name, r.enabled, `+rootItems+`
		FROM library_root r ORDER BY r.path`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var out []Root
	var counts []int
	for rows.Next() {
		var r Root
		var n int
		if err := rows.Scan(&r.ID, &r.Path, &r.Name, &r.Enabled, &n); err != nil {
			return nil, nil, err
		}
		out = append(out, r)
		counts = append(counts, n)
	}
	return out, counts, rows.Err()
}

// ErrRootUnavailable is returned when a music folder is missing, or is empty although the
// library has tracks or playlists from it. They are kept, because the folder is most likely
// an unmounted drive or share.
var ErrRootUnavailable = errors.New("music folder is missing or empty")

// rootAvailable reports whether the folder at path can be scanned. A folder with no entries
// counts as unavailable when the library already has items (tracks or playlists) from it.
func rootAvailable(path string, items int) bool {
	fi, err := os.Stat(path)
	if err != nil || !fi.IsDir() {
		return false
	}
	if items == 0 {
		return true
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	_, err = f.ReadDir(1)
	return err == nil
}

// ErrBusy is returned by TryScanAll when a scan is already running.
var ErrBusy = errors.New("a scan is already running")

// TryScanAll starts a scan of every enabled root unless one is already running.
func (s *Scanner) TryScanAll(ctx context.Context, full bool) error {
	if !s.scanMu.TryLock() {
		return ErrBusy
	}
	defer s.scanMu.Unlock()
	return s.scanAllLocked(ctx, full)
}

// ScanAll scans every enabled root, waiting for a running scan to finish first.
// With full set, every file is re-parsed even if its size and mtime are unchanged.
func (s *Scanner) ScanAll(ctx context.Context, full bool) error {
	s.scanMu.Lock()
	defer s.scanMu.Unlock()
	return s.scanAllLocked(ctx, full)
}

func (s *Scanner) scanAllLocked(ctx context.Context, full bool) error {
	roots, err := s.Roots(ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	s.updateStatus(func(st *Status) {
		*st = Status{Running: true, Full: full, StartedAt: &now}
	}, true)
	var errs []error
	changed, err := s.refreshLibrary(ctx)
	if err != nil {
		errs = append(errs, fmt.Errorf("refresh the library: %w", err))
	}
	// Versions up to 0.17.1 left the playlists of a removed music folder behind.
	if err := s.db.InTx(ctx, func(tx *sql.Tx) error {
		stray, err := removeStrayPlaylists(ctx, tx)
		if err != nil || !stray {
			return err
		}
		changed = true
		_, err = store.BumpSystemUpdateID(ctx, tx)
		return err
	}); err != nil {
		errs = append(errs, fmt.Errorf("remove stray playlists: %w", err))
	}
	for _, r := range roots {
		if !r.Enabled {
			continue
		}
		c, err := s.scanRoot(ctx, r, nil, full)
		changed = changed || c
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", r.Path, err))
			if ctx.Err() != nil {
				break
			}
		}
	}
	s.finish(ctx, changed)
	st := s.Status()
	s.log.Info().Int("files", st.Total).Int("added", st.Added).Int("updated", st.Updated).
		Int("removed", st.Removed).Int("errors", len(st.Errors)).Dur("took", time.Since(now)).Msg("scan finished")
	return errors.Join(errs...)
}

// ScanDirs rescans the given directories (recursively) inside root.
func (s *Scanner) ScanDirs(ctx context.Context, r Root, dirs []string) error {
	s.scanMu.Lock()
	defer s.scanMu.Unlock()
	now := time.Now()
	s.updateStatus(func(st *Status) { *st = Status{Running: true, StartedAt: &now} }, true)
	changed, err := s.scanRoot(ctx, r, dirs, false)
	s.finish(ctx, changed)
	if errors.Is(err, ErrRootUnavailable) {
		err = fmt.Errorf("%s: %w", r.Path, err)
	}
	return err
}

func (s *Scanner) finish(ctx context.Context, changed bool) {
	now := time.Now()
	s.updateStatus(func(st *Status) {
		st.Running = false
		st.Current = ""
		st.FinishedAt = &now
	}, true)
	if changed {
		s.publishChanged(ctx)
	}
}

func (s *Scanner) publishChanged(ctx context.Context) {
	id, err := store.SystemUpdateID(ctx, s.db.R)
	if err != nil {
		s.log.Warn().Err(err).Msg("read system update id")
	}
	if s.bus != nil {
		s.bus.Publish(
			events.Event{Type: events.LibraryChanged, Key: events.LibraryChanged, Data: map[string]any{"updateId": id}},
		)
	}
}

type knownFile struct {
	id    int64
	size  int64
	mtime int64
	seen  bool
}

type fileJob struct {
	path   string // normalized path stored in the DB
	osPath string // path as found on disk
	relDir string
	size   int64
	mtime  int64
	update bool
}

type parsed struct {
	fileJob
	info      *meta.Info
	art       *artwork.Image
	artSource string
	artPath   string
	err       error
}

// scanRoot scans root (or only the given subdirectories), without the music folders inside it,
// and reports whether anything changed.
func (s *Scanner) scanRoot(ctx context.Context, root Root, dirs []string, full bool) (bool, error) {
	nested, claimed, err := s.claimNested(ctx, root)
	if err != nil {
		return false, err
	}
	changed, err := s.scanWithout(ctx, root, nested, dirs, full)
	return claimed || changed, err
}

// scanWithout is scanRoot's scan, which leaves out the nested music folders.
func (s *Scanner) scanWithout(ctx context.Context, root Root, nested, dirs []string, full bool) (bool, error) {
	var items int
	if err := s.db.R.QueryRowContext(ctx, `SELECT `+rootItems+` FROM library_root r WHERE r.id = ?`, root.ID).
		Scan(&items); err != nil {
		return false, err
	}
	if !rootAvailable(root.Path, items) {
		s.addError(root.Path, ErrRootUnavailable)
		return false, ErrRootUnavailable
	}
	if len(dirs) == 0 {
		dirs = []string{root.Path}
	}
	known, err := s.loadKnown(ctx, root, dirs)
	if err != nil {
		return false, err
	}
	var libraryEmpty bool
	var n int
	if err := s.db.R.QueryRowContext(ctx, `SELECT COUNT(*) FROM track`).Scan(&n); err == nil {
		libraryEmpty = n == 0
	}

	jobs := make(chan fileJob, 256)
	results := make(chan parsed, 256)
	folderArt := newFolderArtCache(s)

	var wg sync.WaitGroup
	for range s.opts.Workers {
		wg.Go(func() {
			for j := range jobs {
				results <- s.parse(j, folderArt)
			}
		})
	}

	var walkErr error
	wk := &walker{s: s, root: root, nested: nested, known: known, full: full, jobs: jobs, folderArt: folderArt}
	go func() {
		defer close(jobs)
		walkErr = wk.walk(ctx, dirs)
	}()
	go func() {
		wg.Wait()
		close(results)
	}()

	w := newWriter(s, root, libraryEmpty)
	writeErr := w.consume(ctx, results)
	if walkErr != nil || writeErr != nil || ctx.Err() != nil {
		return w.changed, errors.Join(walkErr, writeErr, ctx.Err())
	}

	// The folder may have gone while walking, e.g. a share dropping: its files would
	// then count as deleted. Keep the tracks written so far.
	if s.afterWalk != nil {
		s.afterWalk()
	}
	if !rootAvailable(root.Path, items) {
		s.addError(root.Path, ErrRootUnavailable)
		// Finalize what was written, but prune nothing.
		return w.changed, errors.Join(ErrRootUnavailable, w.finish(ctx, nil))
	}
	var missing []int64
	for p, k := range known {
		if !k.seen && !under(p, wk.unreadable) {
			missing = append(missing, k.id)
		}
	}
	if err := w.finish(ctx, missing); err != nil {
		return w.changed, err
	}
	// Playlists last, so their entries can match the tracks just written.
	pc, err := s.importPlaylists(ctx, dirs, wk.playlists, append(wk.unreadable, nested...))
	return w.changed || pc, err
}

// claimNested gives the tracks of every music folder inside another one to the inner folder,
// keeping their IDs, and returns the paths of the folders inside root. Tracks are in the outer
// folder until the inner one is added.
func (s *Scanner) claimNested(ctx context.Context, root Root) (nested []string, changed bool, err error) {
	roots, err := s.Roots(ctx)
	if err != nil {
		return nil, false, err
	}
	const sep = string(filepath.Separator)
	err = s.db.InTx(ctx, func(tx *sql.Tx) error {
		// Roots are sorted by path, so a folder comes after those around it.
		for i, inner := range roots {
			for _, outer := range roots[:i] {
				rel, inside := strings.CutPrefix(inner.Path, strings.TrimSuffix(outer.Path, sep)+sep)
				if !inside {
					continue
				}
				if outer.ID == root.ID {
					nested = append(nested, inner.Path)
				}
				// The cleared mtime makes the next scan read the files again, as rel_dir can be
				// part of an album's key.
				res, err := tx.ExecContext(ctx, `UPDATE track SET root_id = ?, rel_dir = substr(rel_dir, ?), mtime = 0
					WHERE root_id = ? AND path >= ? AND path < ?`, inner.ID, utf8.RuneCountInString(rel)+2, outer.ID,
					inner.Path+sep, inner.Path+string(rune(filepath.Separator+1)))
				if err != nil {
					return err
				}
				n, err := res.RowsAffected()
				if err != nil {
					return err
				}
				changed = changed || n > 0
			}
		}
		if !changed {
			return nil
		}
		return finalize(ctx, tx, nil) // the inner folder may be switched off
	})
	return nested, changed && err == nil, err
}

func (s *Scanner) loadKnown(ctx context.Context, root Root, dirs []string) (map[string]*knownFile, error) {
	known := map[string]*knownFile{}
	for _, d := range dirs {
		d = normPath(filepath.Clean(d))
		var rows *sql.Rows
		var err error
		if d == root.Path {
			rows, err = s.db.R.QueryContext(ctx, `SELECT id, path, size, mtime FROM track WHERE root_id = ?`, root.ID)
		} else {
			lo := d + string(filepath.Separator)
			hi := d + string(rune(filepath.Separator+1))
			rows, err = s.db.R.QueryContext(ctx, `SELECT id, path, size, mtime FROM track
				WHERE root_id = ? AND path >= ? AND path < ?`, root.ID, lo, hi)
		}
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			k := &knownFile{}
			var p string
			if err := rows.Scan(&k.id, &p, &k.size, &k.mtime); err != nil {
				rows.Close()
				return nil, err
			}
			known[p] = k
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return known, nil
}

// under reports whether p is one of the dirs or inside one. dirs are as the walk saw
// them; p is a stored path.
func under(p string, dirs []string) bool {
	for _, d := range dirs {
		d = normPath(d)
		if p == d || strings.HasPrefix(p, d+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// skipDir reports directories that never contain music.
func skipDir(name string) bool {
	return strings.HasPrefix(name, ".") || name == "@eaDir" || name == "#recycle" || name == "$RECYCLE.BIN"
}

func skipFile(name string) bool {
	return strings.HasPrefix(name, ".") // includes AppleDouble "._*" files
}

// walker walks a root's folders and sends the files to parse to jobs.
type walker struct {
	s         *Scanner
	root      Root
	nested    []string // music folders inside root, which have their own scan
	known     map[string]*knownFile
	full      bool
	jobs      chan<- fileJob
	folderArt *folderArtCache
	// Written by the walk, read once it is done.
	playlists  []string // playlist files found
	unreadable []string // folders and archives that could not be read
}

func (w *walker) walk(ctx context.Context, dirs []string) error {
	for _, dir := range dirs {
		err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				return w.walkError(p, d, err)
			}
			if d.IsDir() {
				if p != dir && (skipDir(d.Name()) || slices.Contains(w.nested, normPath(p))) {
					return fs.SkipDir
				}
				return nil
			}
			return w.file(ctx, p, d)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func (w *walker) walkError(p string, d fs.DirEntry, err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	w.s.addError(p, err)
	// Files below a folder that could not be read are not deleted files.
	w.unreadable = append(w.unreadable, p)
	if d != nil && d.IsDir() {
		return fs.SkipDir
	}
	return nil
}

// file notes a folder image or playlist, or queues an audio file or archive.
func (w *walker) file(ctx context.Context, p string, d fs.DirEntry) error {
	name := d.Name()
	if skipFile(name) {
		return nil
	}
	if artwork.FindFolderArt([]string{name}) != "" {
		w.folderArt.note(filepath.Dir(p), name)
		return nil
	}
	if zipfs.IsZip(name) && d.Type().IsRegular() {
		return w.zip(ctx, p, d)
	}
	if isPlaylistFile(name) {
		if d.Type().IsRegular() {
			w.playlists = append(w.playlists, p)
		}
		return nil
	}
	if !meta.Supported(name) || !d.Type().IsRegular() {
		return nil
	}
	info, err := d.Info()
	if err != nil {
		w.s.addError(p, err)
		return nil
	}
	return w.queue(ctx, p, info.Size(), info.ModTime().Unix())
}

// queue sends a file to the parsers unless it is known and unchanged.
func (w *walker) queue(ctx context.Context, p string, size, mtime int64) error {
	np := normPath(p)
	job := fileJob{path: np, osPath: p, size: size, mtime: mtime}
	rel, _ := filepath.Rel(w.root.Path, filepath.Dir(np))
	if rel == "." {
		rel = ""
	}
	job.relDir = filepath.ToSlash(rel)
	w.s.updateStatus(func(st *Status) { st.Total++; st.Scanned++; st.Current = np }, false)
	if k, ok := w.known[np]; ok {
		k.seen = true
		if !w.full && k.size == job.size && k.mtime == job.mtime {
			return nil
		}
		job.update = true
	}
	select {
	case w.jobs <- job:
	case <-ctx.Done():
		return ctx.Err()
	}
	return nil
}

// zip queues the audio files stored in a zip archive as if the archive were a
// folder: "Album.zip/01 Track.flac". An archive next to a folder of the same name
// has been extracted there, so only the folder is scanned. Entries take the
// archive's modification time, so an unchanged archive is not read again.
func (w *walker) zip(ctx context.Context, p string, d fs.DirEntry) error {
	if st, err := os.Stat(strings.TrimSuffix(p, filepath.Ext(p))); err == nil && st.IsDir() {
		return nil
	}
	info, err := d.Info()
	if err != nil {
		w.s.addError(p, err)
		w.unreadable = append(w.unreadable, p)
		return nil
	}
	entries, err := zipfs.List(p)
	if err != nil {
		w.s.addError(p, err)
		w.unreadable = append(w.unreadable, p)
		return nil
	}
	for _, e := range entries {
		if skipEntry(e.Name) {
			continue
		}
		name := path.Base(e.Name)
		vp := zipfs.Join(p, e.Name)
		if artwork.FindFolderArt([]string{name}) != "" {
			w.folderArt.note(filepath.Dir(vp), name)
			continue
		}
		if !meta.Supported(name) {
			continue
		}
		if e.Compressed {
			w.s.addError(vp, zipfs.ErrCompressed)
			continue
		}
		if err := w.queue(ctx, vp, e.Size, info.ModTime().Unix()); err != nil {
			return err
		}
	}
	return nil
}

// skipEntry reports archive entries that are not part of the music, such as the
// "__MACOSX" folder and AppleDouble files that macOS adds to archives.
func skipEntry(name string) bool {
	parts := strings.Split(name, "/")
	for i, part := range parts {
		if i < len(parts)-1 && (skipDir(part) || part == "__MACOSX") {
			return true
		}
	}
	return skipFile(parts[len(parts)-1])
}

func (s *Scanner) addError(path string, err error) {
	s.log.Debug().Err(err).Str("path", path).Msg("scan error")
	s.updateStatus(func(st *Status) {
		if len(st.Errors) < 100 {
			st.Errors = append(st.Errors, ScanError{Path: path, Error: err.Error()})
		}
	}, false)
}

func (s *Scanner) parse(j fileJob, folderArt *folderArtCache) parsed {
	res := parsed{fileJob: j}
	info, err := s.readInfo(j)
	if err != nil {
		res.err = err
		return res
	}
	res.info = info
	if info.Picture != nil {
		if img := s.prepareCover("embedded", j.path, info.Picture.Data, info.Picture.MIME); img != nil {
			res.art, res.artSource, res.artPath = img, "embedded", j.path
		}
		info.Picture = nil // release the bytes early
	}
	if res.art == nil {
		if img, path := folderArt.get(filepath.Dir(j.osPath)); img != nil {
			res.art, res.artSource, res.artPath = img, "folder", path
		}
	}
	return res
}

// readInfo reads a file's tags. A panic on malformed data is returned as an error, so
// that one file can't stop the server.
func (s *Scanner) readInfo(j fileJob) (info *meta.Info, err error) {
	defer func() {
		if v := recover(); v != nil {
			s.logPanic(j.path, v)
			info, err = nil, fmt.Errorf("cannot read the tags: %v", v)
		}
	}()
	return s.readTags(j.osPath)
}

// prepareCover prepares and saves the cover image from path. It returns nil if the image
// can't be used; a panic while decoding it is also listed as a scan error.
func (s *Scanner) prepareCover(source, path string, data []byte, mime string) (cover *artwork.Image) {
	defer func() {
		if v := recover(); v != nil {
			s.logPanic(path, v)
			s.addError(path, fmt.Errorf("cannot read the %s cover image: %v", source, v))
		}
	}()
	img := s.prepareArt(data, mime)
	if img == nil || s.art.Save(img) != nil {
		return nil
	}
	return img
}

func (s *Scanner) logPanic(path string, v any) {
	s.log.Error().Str("path", path).Interface("panic", v).Str("stack", string(debug.Stack())).Msg("scanner panic")
}

// normPath converts macOS's NFD file names to NFC. Other systems keep names as
// they are, because their file systems are normalization-sensitive and the
// stored path must still open the file.
func normPath(p string) string {
	if runtime.GOOS == "darwin" {
		return norm.NFC.String(p)
	}
	return p
}

// folderArtCache resolves and prepares folder images once per directory.
type folderArtCache struct {
	s     *Scanner
	mu    sync.Mutex
	names map[string]string // dir -> image file name noted during the walk
	done  map[string]*folderArtEntry
}

type folderArtEntry struct {
	once sync.Once
	img  *artwork.Image
	path string
}

func newFolderArtCache(s *Scanner) *folderArtCache {
	return &folderArtCache{s: s, names: map[string]string{}, done: map[string]*folderArtEntry{}}
}

func (c *folderArtCache) note(dir, name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if cur, ok := c.names[dir]; !ok || artwork.FindFolderArt([]string{cur, name}) == name {
		c.names[dir] = name
	}
}

// get returns the folder image for dir, looking in the parent directory for
// disc subfolders such as "CD1".
func (c *folderArtCache) get(dir string) (*artwork.Image, string) {
	c.mu.Lock()
	e, ok := c.done[dir]
	if !ok {
		e = &folderArtEntry{}
		c.done[dir] = e
	}
	c.mu.Unlock()
	e.once.Do(func() {
		path := c.find(dir)
		if path == "" && discDirRe.MatchString(filepath.Base(dir)) {
			path = c.find(filepath.Dir(dir))
		}
		if path == "" {
			return
		}
		data, err := zipfs.ReadFile(path)
		if err != nil {
			return
		}
		np := normPath(path)
		if img := c.s.prepareCover("folder", np, data, ""); img != nil {
			e.img, e.path = img, np
		}
	})
	return e.img, e.path
}

func (c *folderArtCache) find(dir string) string {
	c.mu.Lock()
	name, ok := c.names[dir]
	c.mu.Unlock()
	if ok {
		return filepath.Join(dir, name)
	}
	// Not seen during this walk (partial scan, or a parent directory): list it.
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.Type().IsRegular() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	if n := artwork.FindFolderArt(names); n != "" {
		return filepath.Join(dir, n)
	}
	return ""
}
