package artwork

import (
	"archive/zip"
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/rs/zerolog"

	"github.com/brassy/brassy/internal/store"
	"github.com/brassy/brassy/internal/zipfs"
)

func pngBytes(t *testing.T, w, h int, c color.Color) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestPrepareAndServe(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := store.Open(ctx, filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	svc := New(db, dir, zerolog.Nop())

	img := Prepare(pngBytes(t, 800, 400, color.RGBA{R: 200, G: 30, B: 40, A: 255}), "")
	if img == nil || img.MIME != "image/png" || img.Width != 800 || img.Height != 400 {
		t.Fatalf("prepare: %+v", img)
	}
	if img.Color != "#c81e28" {
		t.Errorf("dominant colour = %s", img.Color)
	}
	if Prepare([]byte("not an image"), "") != nil {
		t.Error("garbage accepted")
	}
	if err := svc.Save(img); err != nil {
		t.Fatal(err)
	}
	id, err := Upsert(ctx, db.W, img, "folder", "/nowhere/cover.png")
	if err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	mux.Handle("GET /art/{id}", svc)
	get := func(path string, hdr ...string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if len(hdr) == 2 {
			req.Header.Set(hdr[0], hdr[1])
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	rec := get("/art/" + itoa(id) + "?size=300")
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("resized: %d %v", rec.Code, rec.Header())
	}
	resized, err := jpeg.Decode(rec.Body)
	if err != nil {
		t.Fatal(err)
	}
	if b := resized.Bounds(); b.Dx() != 300 || b.Dy() != 150 {
		t.Errorf("resized to %v", b)
	}
	etag := rec.Header().Get("ETag")
	if etag == "" || !strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
		t.Errorf("cache headers: %v", rec.Header())
	}
	cached := get("/art/"+itoa(id)+"?size=300", "If-None-Match", etag)
	if cached.Code != http.StatusNotModified || cached.Header().Get("ETag") != etag ||
		!strings.Contains(cached.Header().Get("Cache-Control"), "immutable") {
		t.Errorf("etag revalidation: %d %v", cached.Code, cached.Header())
	}
	if rec := get("/art/" + itoa(id)); rec.Code != 200 || rec.Header().Get("Content-Type") != "image/png" {
		t.Errorf("original: %d %v", rec.Code, rec.Header())
	}
	if rec := get("/art/999"); rec.Code != 404 {
		t.Errorf("missing: %d", rec.Code)
	}
}

func TestUnavailableCoverNotCacheable(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := store.Open(ctx, filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	svc := New(db, dir, zerolog.Nop())

	// Neither the cache nor the source file holds the image.
	img := Prepare(pngBytes(t, 80, 80, color.RGBA{R: 200, A: 255}), "")
	id, err := Upsert(ctx, db.W, img, "folder", filepath.Join(dir, "cover.png"))
	if err != nil {
		t.Fatal(err)
	}
	for _, size := range []int{0, 300} {
		rec := httptest.NewRecorder()
		svc.Serve(rec, httptest.NewRequest(http.MethodGet, "/art", nil), id, size)
		h := rec.Header()
		if rec.Code != http.StatusNotFound || h.Get("ETag") != "" || h.Get("Cache-Control") != "" {
			t.Errorf("size %d: %d %v", size, rec.Code, h)
		}
	}
}

func TestFolderCoverInZipAfterCacheCleared(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := store.Open(ctx, filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	svc := New(db, dir, zerolog.Nop())

	cover := pngBytes(t, 80, 80, color.RGBA{R: 200, A: 255})
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.CreateHeader(&zip.FileHeader{Name: "cover.png", Method: zip.Store})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(cover); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(dir, "Album.zip")
	if err := os.WriteFile(archive, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	// Nothing is saved to the cache, as after it has been cleared.
	id, err := Upsert(ctx, db.W, Prepare(cover, ""), "folder", zipfs.Join(archive, "cover.png"))
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	svc.Serve(rec, httptest.NewRequest(http.MethodGet, "/art", nil), id, 0)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), cover) {
		t.Fatalf("original: %d, %d bytes", rec.Code, rec.Body.Len())
	}
}

func TestHelpers(t *testing.T) {
	if got := FindFolderArt([]string{"back.jpg", "Folder.JPG", "cover.png", "x.flac"}); got != "cover.png" {
		t.Errorf("FindFolderArt = %q", got)
	}
	if got := FindFolderArt([]string{"front.webp", "notes.txt"}); got != "front.webp" {
		t.Errorf("FindFolderArt = %q", got)
	}
	for in, want := range map[int]int{0: 0, 50: 64, 64: 64, 250: 300, 601: 1200, 5000: 0} {
		if got := SnapSize(in); got != want {
			t.Errorf("SnapSize(%d) = %d, want %d", in, got, want)
		}
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
