package zipfs

import (
	"archive/zip"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// writeZip writes an archive with the given entries; names starting with "z:" are deflated.
func writeZip(t *testing.T, path string, entries map[string]string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	for name, body := range entries {
		method := zip.Store
		if name[:2] == "z:" {
			name, method = name[2:], zip.Deflate
		}
		e, err := w.CreateHeader(&zip.FileHeader{Name: name, Method: method})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestSplit(t *testing.T) {
	sep := string(filepath.Separator)
	a, e, ok := Split(filepath.Join(sep, "m", "Album.ZIP", "CD1", "01.flac"))
	if !ok || a != filepath.Join(sep, "m", "Album.ZIP") || e != "CD1/01.flac" {
		t.Errorf("Split = %q %q %v", a, e, ok)
	}
	if _, _, ok := Split(filepath.Join(sep, "m", "Album.zip")); ok {
		t.Error("the archive itself is not inside an archive")
	}
	if _, _, ok := Split(filepath.Join(sep, "m", "Album", "01.flac")); ok {
		t.Error("plain path split")
	}
}

func TestOpen(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "Album.zip")
	// "Café" with a combining accent (NFD), as macOS tools may write it.
	writeZip(t, archive, map[string]string{"01.flac": "0123456789", "Café.flac": "abc", "z:02.flac": "deflated"})

	f, err := Open(Join(archive, "01.flac"))
	if err != nil {
		t.Fatal(err)
	}
	if f.Size() != 10 {
		t.Errorf("size %d", f.Size())
	}
	if _, err := f.Seek(4, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(f)
	if string(b) != "456789" {
		t.Errorf("read after seek: %q", b)
	}
	f.Close()

	if b, err := ReadFile(Join(archive, "Café.flac")); err != nil || string(b) != "abc" {
		t.Errorf("NFC name: %q %v", b, err)
	}
	if _, err := Open(Join(archive, "02.flac")); !errors.Is(err, ErrCompressed) {
		t.Errorf("compressed entry: %v", err)
	}
	if _, err := Open(Join(archive, "03.flac")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing entry: %v", err)
	}

	plain := filepath.Join(dir, "plain.flac")
	if err := os.WriteFile(plain, []byte("disk"), 0o644); err != nil {
		t.Fatal(err)
	}
	if b, err := ReadFile(plain); err != nil || string(b) != "disk" {
		t.Errorf("disk file: %q %v", b, err)
	}

	entries, err := List(archive)
	if err != nil || len(entries) != 3 {
		t.Fatalf("List: %v %v", entries, err)
	}
	for _, e := range entries {
		if e.Compressed != (e.Name == "02.flac") {
			t.Errorf("entry %+v", e)
		}
	}
}
