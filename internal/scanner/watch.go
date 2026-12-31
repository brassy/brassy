package scanner

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"
)

// DefaultDebounce is how long the watcher waits for a burst of file events to settle.
const DefaultDebounce = 2 * time.Second

// defaultRootCheck is how often the watcher checks whether a missing music folder is back,
// or a watched one has gone, as when a drive or share is mounted or unmounted.
const defaultRootCheck = 30 * time.Second

// Watch watches every enabled root for changes and rescans the affected
// directories, following roots as they are added, removed and switched. It also runs a
// full incremental scan every interval (0 disables it), which covers file
// systems where change notifications are unreliable. A music folder that is missing is
// watched and scanned once it appears. It blocks until ctx is cancelled.
func (s *Scanner) Watch(ctx context.Context, interval, debounce time.Duration) error {
	if debounce <= 0 {
		debounce = DefaultDebounce
	}
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	defer w.Close()

	watched := map[string]bool{}
	if _, err := s.watchRoots(ctx, w, watched); err != nil {
		return err
	}
	check := time.NewTicker(s.rootCheck)
	defer check.Stop()

	var tick <-chan time.Time
	if interval > 0 {
		t := time.NewTicker(interval)
		defer t.Stop()
		tick = t.C
	}
	pending := map[string]bool{}
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	followRoots := func() {
		back, err := s.watchRoots(ctx, w, watched)
		if err != nil && ctx.Err() == nil {
			s.log.Warn().Err(err).Msg("file watcher roots")
		}
		for _, root := range back {
			pending[root] = true
			timer.Reset(debounce)
		}
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-s.rootsChanged:
			followRoots()
		case <-check.C:
			followRoots()
		case <-tick:
			if err := s.TryScanAll(ctx, false); err != nil && !errors.Is(err, ErrBusy) && ctx.Err() == nil {
				s.log.Warn().Err(err).Msg("periodic scan")
			}
		case err, ok := <-w.Errors:
			if !ok {
				return nil
			}
			s.log.Warn().Err(err).Msg("file watcher")
		case ev, ok := <-w.Events:
			if !ok {
				return nil
			}
			for _, dir := range s.changedDirs(w, ev) {
				pending[dir] = true
				timer.Reset(debounce)
			}
		case <-timer.C:
			dirs := pending
			pending = map[string]bool{}
			s.rescan(ctx, dirs)
		}
	}
}

// changedDirs returns the directories ev needs rescanned, and watches a directory it creates.
func (s *Scanner) changedDirs(w *fsnotify.Watcher, ev fsnotify.Event) []string {
	if !s.relevant(ev) {
		return nil
	}
	dir := filepath.Dir(ev.Name)
	if ev.Has(fsnotify.Create) {
		if st, err := os.Stat(ev.Name); err == nil && st.IsDir() {
			s.addWatches(w, ev.Name)
			dir = ev.Name
		}
	}
	if ev.Has(fsnotify.Remove) || ev.Has(fsnotify.Rename) {
		// The name may have been a directory; rescanning it prunes its tracks.
		return []string{ev.Name, dir}
	}
	return []string{dir}
}

func (s *Scanner) relevant(ev fsnotify.Event) bool {
	if ev.Op == fsnotify.Chmod {
		return false
	}
	return !skipDir(filepath.Base(ev.Name))
}

// watchRoots makes w watch the enabled roots that are available and stop watching the
// others. watched maps each enabled root's path to whether it is watched; false marks a
// root that was missing. It returns the roots that were missing and are back, which
// need a scan.
func (s *Scanner) watchRoots(ctx context.Context, w *fsnotify.Watcher, watched map[string]bool) ([]string, error) {
	roots, counts, err := s.rootsWithCounts(ctx)
	if err != nil {
		return nil, err
	}
	want := map[string]bool{}
	var wantList []string
	for i, r := range roots {
		if r.Enabled {
			want[r.Path] = rootAvailable(r.Path, counts[i])
			wantList = append(wantList, r.Path)
		}
	}
	for root, on := range watched {
		if avail, ok := want[root]; ok && (avail || !on) {
			continue
		}
		if on {
			unwatch(w, root, wantList)
		}
		if _, ok := want[root]; !ok {
			delete(watched, root)
		} else {
			s.log.Info().Str("dir", root).Msg("music folder gone; waiting for it to come back")
			watched[root] = false
		}
	}
	var back []string
	for root, avail := range want {
		on, known := watched[root]
		switch {
		case on:
		case avail:
			s.addWatches(w, root)
			if known {
				s.log.Info().Str("dir", root).Msg("music folder is back; scanning it")
				back = append(back, root)
			}
			watched[root] = true
		default:
			watched[root] = false
		}
	}
	return back, nil
}

// unwatch removes the watches under root, except those inside another root in keep.
func unwatch(w *fsnotify.Watcher, root string, keep []string) {
	var others []string
	for _, k := range keep {
		if k != root {
			others = append(others, k)
		}
	}
	for _, p := range w.WatchList() {
		if under(p, []string{root}) && !under(p, others) {
			_ = w.Remove(p)
		}
	}
}

func (s *Scanner) addWatches(w *fsnotify.Watcher, dir string) {
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil //nolint:nilerr // unreadable entries are skipped, not fatal
		}
		if p != dir && skipDir(d.Name()) {
			return fs.SkipDir
		}
		if err := w.Add(p); err != nil {
			s.log.Warn().Err(err).Str("dir", p).Msg("cannot watch directory")
		}
		return nil
	})
}

// rescan maps changed paths to their roots and scans the smallest set of directories.
func (s *Scanner) rescan(ctx context.Context, changed map[string]bool) {
	roots, err := s.Roots(ctx)
	if err != nil {
		s.log.Warn().Err(err).Msg("rescan")
		return
	}
	byRoot := map[int64][]string{}
	rootByID := map[int64]Root{}
	for p := range changed {
		// Roots are sorted by path, so the last match is the innermost.
		for _, r := range slices.Backward(roots) {
			if !under(p, []string{r.Path}) {
				continue
			}
			if r.Enabled {
				byRoot[r.ID] = append(byRoot[r.ID], p)
				rootByID[r.ID] = r
			}
			break
		}
	}
	for id, dirs := range byRoot {
		dirs = minimalDirs(dirs)
		s.log.Debug().Strs("dirs", dirs).Msg("rescanning changed directories")
		if err := s.ScanDirs(ctx, rootByID[id], dirs); err != nil && ctx.Err() == nil {
			s.log.Warn().Err(err).Msg("rescan")
		}
	}
}

// minimalDirs drops directories nested inside others in the list.
func minimalDirs(dirs []string) []string {
	sort.Strings(dirs)
	var out []string
	for _, d := range dirs {
		if len(out) > 0 {
			last := out[len(out)-1]
			if d == last || strings.HasPrefix(d, last+string(filepath.Separator)) {
				continue
			}
		}
		out = append(out, d)
	}
	return out
}
