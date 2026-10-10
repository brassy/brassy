// Package zipfs reads files stored inside zip archives as if the archive were a
// folder: "/music/Album.zip/01 Track.flac" names the entry "01 Track.flac" of
// "/music/Album.zip". Only stored (uncompressed) entries can be opened, since
// streaming needs to seek. Downloads from Bandcamp, for example, store their files
// this way.
//
// Files and archives are only ever opened read-only (os.Open); nothing here
// writes to, extracts or modifies them.
package zipfs

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"
)

// ErrCompressed is returned for entries that are compressed and so cannot be read in place.
var ErrCompressed = errors.New("compressed zip entry; only stored entries can be played")

// IsZip reports whether name has a .zip extension.
func IsZip(name string) bool {
	return strings.EqualFold(filepath.Ext(name), ".zip")
}

// Split splits a path inside an archive into the archive's path and the entry name
// (with forward slashes). ok is false when no path element before the last one ends
// in .zip.
func Split(p string) (archive, entry string, ok bool) {
	sep := string(filepath.Separator)
	parts := strings.Split(p, sep)
	for i := 0; i < len(parts)-1; i++ {
		if IsZip(parts[i]) {
			return strings.Join(parts[:i+1], sep), strings.Join(parts[i+1:], "/"), true
		}
	}
	return "", "", false
}

// Join returns the path of an entry inside an archive.
func Join(archive, entry string) string {
	return filepath.Join(archive, filepath.FromSlash(entry))
}

// File is an open file, on disk or inside an archive.
type File interface {
	io.ReadSeekCloser
	Size() int64
	ModTime() time.Time
}

// Open opens a file on disk or, failing that, an entry inside an archive.
func Open(p string) (File, error) {
	f, err := os.Open(p)
	if err == nil {
		st, err := f.Stat()
		if err != nil {
			f.Close()
			return nil, err
		}
		if st.IsDir() {
			f.Close()
			return nil, fmt.Errorf("%s: is a directory", p)
		}
		return &diskFile{File: f, size: st.Size(), mtime: st.ModTime()}, nil
	}
	archive, entry, ok := Split(p)
	if !ok {
		return nil, err
	}
	return openEntry(archive, entry)
}

// ReadFile reads a whole file on disk or inside an archive.
func ReadFile(p string) ([]byte, error) {
	f, err := Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

// Entry is a file inside an archive.
type Entry struct {
	Name       string // with forward slashes
	Size       int64
	Compressed bool
}

// List returns the files in an archive, in archive order.
func List(archive string) ([]Entry, error) {
	r, err := zip.OpenReader(archive)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	out := make([]Entry, 0, len(r.File))
	for _, f := range r.File {
		if f.FileInfo().IsDir() || strings.HasSuffix(f.Name, "/") {
			continue
		}
		out = append(out, Entry{Name: f.Name, Size: int64(f.UncompressedSize64), Compressed: f.Method != zip.Store})
	}
	return out, nil
}

func openEntry(archive, entry string) (File, error) {
	f, err := os.Open(archive)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	r, err := zip.NewReader(f, st.Size())
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("%s: %w", archive, err)
	}
	// Stored paths are NFC on macOS, while names inside the archive may be either form.
	want := norm.NFC.String(entry)
	for _, zf := range r.File {
		if zf.Name != entry && norm.NFC.String(zf.Name) != want {
			continue
		}
		if zf.Method != zip.Store || zf.CompressedSize64 != zf.UncompressedSize64 {
			f.Close()
			return nil, fmt.Errorf("%s in %s: %w", entry, archive, ErrCompressed)
		}
		off, err := zf.DataOffset()
		if err != nil {
			f.Close()
			return nil, err
		}
		size := int64(zf.UncompressedSize64)
		mtime := zf.Modified
		if mtime.IsZero() {
			mtime = st.ModTime()
		}
		return &entryFile{SectionReader: io.NewSectionReader(f, off, size), f: f, mtime: mtime}, nil
	}
	f.Close()
	return nil, &fs.PathError{Op: "open", Path: Join(archive, entry), Err: fs.ErrNotExist}
}

type diskFile struct {
	*os.File
	size  int64
	mtime time.Time
}

func (d *diskFile) Size() int64        { return d.size }
func (d *diskFile) ModTime() time.Time { return d.mtime }

type entryFile struct {
	*io.SectionReader
	f     *os.File
	mtime time.Time
}

func (e *entryFile) Close() error       { return e.f.Close() }
func (e *entryFile) ModTime() time.Time { return e.mtime }
