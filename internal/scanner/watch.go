package scanner

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"
)

// DefaultDebounce is how long the watcher waits for a burst of file events to settle.
const DefaultDebounce = 2 * time.Second

// Watch watches every enabled root for changes and rescans the affected
// directories, following roots as they are added, removed and switched. It also runs a
// full incremental scan every interval (0 disables it), which covers file
// systems where change notifications are unreliable. It blocks until ctx is
// cancelled.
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
	if err := s.watchRoots(ctx, w, watched); err != nil {
		return err
	}

	var tick <-chan time.Time
	if interval > 0 {
		t := time.NewTicker(interval)
		defer t.Stop()
		tick = t.C
	}
	pending := map[string]bool{}
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-s.rootsChanged:
			if err := s.watchRoots(ctx, w, watched); err != nil && ctx.Err() == nil {
				s.log.Warn().Err(err).Msg("file watcher roots")
			}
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
			if s.relevant(ev) {
				dir := filepath.Dir(ev.Name)
				if ev.Has(fsnotify.Create) {
					if st, err := os.Stat(ev.Name); err == nil && st.IsDir() {
						s.addWatches(w, ev.Name)
						dir = ev.Name
					}
				}
				if ev.Has(fsnotify.Remove) || ev.Has(fsnotify.Rename) {
					// The name may have been a directory; rescanning it prunes its tracks.
					pending[ev.Name] = true
				}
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

func (s *Scanner) relevant(ev fsnotify.Event) bool {
	if ev.Op == fsnotify.Chmod {
		return false
	}
	name := filepath.Base(ev.Name)
	return !strings.HasPrefix(name, ".") && name != "@eaDir"
}

// watchRoots makes w watch the enabled roots and stop watching the others. watched holds
// the paths of the roots being watched, and is updated.
func (s *Scanner) watchRoots(ctx context.Context, w *fsnotify.Watcher, watched map[string]bool) error {
	roots, err := s.Roots(ctx)
	if err != nil {
		return err
	}
	want := map[string]bool{}
	var wantList []string
	for _, r := range roots {
		if r.Enabled {
			want[r.Path] = true
			wantList = append(wantList, r.Path)
		}
	}
	for root := range watched {
		if want[root] {
			continue
		}
		delete(watched, root)
		for _, p := range w.WatchList() {
			// A directory that is also inside a root still watched stays.
			if under(p, []string{root}) && !under(p, wantList) {
				_ = w.Remove(p)
			}
		}
	}
	for root := range want {
		if !watched[root] {
			s.addWatches(w, root)
			watched[root] = true
		}
	}
	return nil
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
		for _, r := range roots {
			if r.Enabled && (p == r.Path || strings.HasPrefix(p, r.Path+string(filepath.Separator))) {
				byRoot[r.ID] = append(byRoot[r.ID], p)
				rootByID[r.ID] = r
				break
			}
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
