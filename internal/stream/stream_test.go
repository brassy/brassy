package stream

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/brassy/brassy/internal/library"
	"github.com/brassy/brassy/internal/mp4seek"
	"github.com/brassy/brassy/internal/store"
)

func TestStream(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := store.Open(ctx, filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	audio := filepath.Join(dir, "a.flac")
	data := make([]byte, 1000)
	for i := range data {
		data[i] = byte(i)
	}
	if err := os.WriteFile(audio, data, 0o644); err != nil {
		t.Fatal(err)
	}
	mustExec := func(q string, args ...any) {
		if _, err := db.W.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	mustExec(`INSERT INTO library_root(id, path, name) VALUES (1, ?, 'r')`, dir)
	mustExec(`INSERT INTO track(id, root_id, path, rel_dir, size, mtime, title, artist, duration_ms, codec, container,
		mime, lossless, added_at, updated_at) VALUES (7, 1, ?, '', 1000, 0, 't', 'a', 1000, 'flac', 'flac', 'audio/flac', 1, 0, 0)`, audio)

	mux := http.NewServeMux()
	mux.Handle("/stream/{id}", &Handler{Library: library.New(db), Log: zerolog.Nop()})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/stream/7?s=x", nil)
	req.Header.Set("Range", "bytes=100-199")
	req.Header.Set("getcontentFeatures.dlna.org", "1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent || len(body) != 100 || body[0] != 100 {
		t.Fatalf("range: %d len=%d", resp.StatusCode, len(body))
	}
	if resp.Header.Get("Content-Type") != "audio/flac" || resp.Header.Get("Accept-Ranges") != "bytes" {
		t.Errorf("headers: %v", resp.Header)
	}
	if resp.Header.Get("contentFeatures.dlna.org") == "" || resp.Header.Get("transferMode.dlna.org") != "Streaming" {
		t.Errorf("missing DLNA headers: %v", resp.Header)
	}

	resp, err = http.Head(srv.URL + "/stream/7")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.ContentLength != 1000 {
		t.Errorf("HEAD: %d len=%d", resp.StatusCode, resp.ContentLength)
	}
	if resp.Header.Get("contentFeatures.dlna.org") != "" {
		t.Error("DLNA headers should only be sent when asked for")
	}

	resp, err = http.Get(srv.URL + "/stream/8")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("missing track: %d", resp.StatusCode)
	}
}

func TestStreamFromZip(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := store.Open(ctx, filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	archive := filepath.Join(dir, "Album.zip")
	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	e, _ := zw.CreateHeader(&zip.FileHeader{Name: "01 Track.flac", Method: zip.Store})
	_, _ = e.Write([]byte("0123456789"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if _, err := db.W.Exec(`INSERT INTO library_root(id, path, name) VALUES (1, ?, 'r')`, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := db.W.Exec(
		`INSERT INTO track(id, root_id, path, rel_dir, size, mtime, title, artist, duration_ms, codec,
		container, mime, lossless, added_at, updated_at) VALUES (7, 1, ?, 'Album.zip', 10, 0, 't', 'a', 1000, 'flac', 'flac',
		'audio/flac', 1, 0, 0)`,
		filepath.Join(archive, "01 Track.flac"),
	); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/stream/{id}", &Handler{Library: library.New(db), Log: zerolog.Nop()})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/stream/7", nil)
	req.Header.Set("Range", "bytes=3-5")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent || string(body) != "345" ||
		resp.Header.Get("Content-Range") != "bytes 3-5/10" {
		t.Errorf("range from zip: %d %q %v", resp.StatusCode, body, resp.Header)
	}
}

// A stream ends when the server shuts down, rather than holding shutdown until the
// player has fetched the whole track.
func TestStreamStopsOnShutdown(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := store.Open(ctx, filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	audio := filepath.Join(dir, "big.flac")
	if err := os.WriteFile(audio, make([]byte, 64<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := db.W.Exec(`INSERT INTO library_root(id, path, name) VALUES (1, ?, 'r')`, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := db.W.Exec(
		`INSERT INTO track(id, root_id, path, rel_dir, size, mtime, title, artist, duration_ms, codec,
		container, mime, lossless, added_at, updated_at) VALUES (1, 1, ?, '', ?, 0, 't', 'a', 1000, 'flac', 'flac',
		'audio/flac', 1, 0, 0)`,
		audio,
		64<<20,
	); err != nil {
		t.Fatal(err)
	}
	serverCtx, shutdown := context.WithCancel(ctx)
	mux := http.NewServeMux()
	mux.Handle("/stream/{id}", &Handler{Library: library.New(db), Log: zerolog.Nop()})
	srv := httptest.NewUnstartedServer(mux)
	srv.Config.BaseContext = func(net.Listener) context.Context { return serverCtx }
	srv.Start()
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/stream/1")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if _, err := io.ReadFull(resp.Body, make([]byte, 1<<20)); err != nil {
		t.Fatal(err)
	}
	shutdown()
	// Over loopback the rest of the file would arrive at once if the stream went on.
	n, _ := io.Copy(io.Discard, resp.Body)
	if n >= 63<<20 {
		t.Errorf("the whole file was sent after shutdown (%d more bytes)", n)
	}
}

// A player that has filled its buffer stops reading, and the server is left blocked
// writing to it. Shutdown must still end that stream at once.
func TestShutdownWithStalledReader(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := store.Open(ctx, filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	audio := filepath.Join(dir, "big.flac")
	if err := os.WriteFile(audio, make([]byte, 64<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := db.W.Exec(`INSERT INTO library_root(id, path, name) VALUES (1, ?, 'r')`, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := db.W.Exec(
		`INSERT INTO track(id, root_id, path, rel_dir, size, mtime, title, artist, duration_ms, codec,
		container, mime, lossless, added_at, updated_at) VALUES (1, 1, ?, '', ?, 0, 't', 'a', 1000, 'flac', 'flac',
		'audio/flac', 1, 0, 0)`,
		audio,
		64<<20,
	); err != nil {
		t.Fatal(err)
	}
	serverCtx, cancel := context.WithCancel(ctx)
	mux := http.NewServeMux()
	mux.Handle("/stream/{id}", &Handler{Library: library.New(db), Log: zerolog.Nop()})
	srv := httptest.NewUnstartedServer(mux)
	srv.Config.BaseContext = func(net.Listener) context.Context { return serverCtx }
	srv.Start()
	defer srv.Close()

	// A raw client that reads the headers and a little audio, then stops reading.
	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte("GET /stream/1 HTTP/1.0\r\n\r\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(conn, make([]byte, 64<<10)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond) // let the server fill the socket buffers and block

	cancel()
	shutdownCtx, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	start := time.Now()
	if err := srv.Config.Shutdown(shutdownCtx); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("shutdown took %v with a stalled reader", d)
	}
}

// OnDone reports how far each stream got, including where a Range started.
func TestDelivery(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := store.Open(ctx, filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	audio := filepath.Join(dir, "a.flac")
	if err := os.WriteFile(audio, make([]byte, 1000), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := db.W.Exec(`INSERT INTO library_root(id, path, name) VALUES (1, ?, 'r')`, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := db.W.Exec(
		`INSERT INTO track(id, root_id, path, rel_dir, size, mtime, title, artist, duration_ms, codec,
		container, mime, lossless, added_at, updated_at) VALUES (7, 1, ?, '', 1000, 0, 't', 'a', 1000, 'flac', 'flac',
		'audio/flac', 1, 0, 0)`,
		audio,
	); err != nil {
		t.Fatal(err)
	}
	got := make(chan Delivery, 4)
	mux := http.NewServeMux()
	mux.Handle(
		"/stream/{id}",
		&Handler{Library: library.New(db), Log: zerolog.Nop(), OnDone: func(d Delivery) { got <- d }},
	)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	get := func(rng string) Delivery {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, srv.URL+"/stream/7", nil)
		if rng != "" {
			req.Header.Set("Range", rng)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		select {
		case d := <-got:
			return d
		case <-time.After(2 * time.Second):
			t.Fatal("no delivery reported")
		}
		return Delivery{}
	}
	if d := get(""); d.TrackID != 7 || d.From != 0 || d.Sent != 1000 || !d.Complete() || d.Addr != "127.0.0.1" {
		t.Errorf("whole: %+v", d)
	}
	if d := get("bytes=600-"); d.From != 600 || d.Sent != 400 || d.End() != 1000 || !d.Complete() {
		t.Errorf("from 600: %+v", d)
	}
	if d := get("bytes=100-199"); d.From != 100 || d.Sent != 100 || d.Complete() {
		t.Errorf("part: %+v", d)
	}
}

// head and from serve the file's first bytes followed by those from an offset on,
// as one body that Range requests address; the delivery counts file offsets.
func TestSplice(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := store.Open(ctx, filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	data := make([]byte, 1000)
	for i := range data {
		data[i] = byte(i % 251)
	}
	audio := filepath.Join(dir, "a.ogg")
	if err := os.WriteFile(audio, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := db.W.Exec(`INSERT INTO library_root(id, path, name) VALUES (1, ?, 'r')`, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := db.W.Exec(
		`INSERT INTO track(id, root_id, path, rel_dir, size, mtime, title, artist, duration_ms, codec,
		container, mime, lossless, added_at, updated_at) VALUES (7, 1, ?, '', 1000, 0, 't', 'a', 1000, 'vorbis', 'ogg',
		'audio/ogg', 0, 0, 0)`,
		audio,
	); err != nil {
		t.Fatal(err)
	}
	got := make(chan Delivery, 4)
	mux := http.NewServeMux()
	mux.Handle(
		"/stream/{id}",
		&Handler{Library: library.New(db), Log: zerolog.Nop(), OnDone: func(d Delivery) { got <- d }},
	)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	get := func(query, rng string) (int, []byte) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, srv.URL+"/stream/7?s=x&n=1&"+query, nil)
		if rng != "" {
			req.Header.Set("Range", rng)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, b
	}
	delivery := func() Delivery {
		t.Helper()
		select {
		case d := <-got:
			return d
		case <-time.After(2 * time.Second):
			t.Fatal("no delivery reported")
		}
		return Delivery{}
	}

	want := append(append([]byte(nil), data[:100]...), data[700:]...)
	if code, b := get("head=100&from=700", ""); code != http.StatusOK || !bytes.Equal(b, want) {
		t.Errorf("splice: %d, %d bytes", code, len(b))
	}
	if d := delivery(); d.From != 0 || d.End() != 1000 || !d.Complete() {
		t.Errorf("splice delivery: %+v", d)
	}
	// A range across the join reads on from the offset.
	if code, b := get(
		"head=100&from=700",
		"bytes=90-119",
	); code != http.StatusPartialContent ||
		!bytes.Equal(b, want[90:120]) {
		t.Errorf("range: %d %v", code, b)
	}
	if d := delivery(); d.From != 90 || d.End() != 720 || d.Complete() {
		t.Errorf("range delivery: %+v", d)
	}
	for _, q := range []string{"head=0&from=10", "head=100&from=50", "head=x&from=700", "from=700"} {
		if code, _ := get(q, ""); code != http.StatusBadRequest {
			t.Errorf("%s: %d", q, code)
		}
	}
	if code, _ := get("head=100&from=5000", ""); code != http.StatusRequestedRangeNotSatisfiable {
		t.Errorf("from past the end: %d", code)
	}
	// An M4A head is rebuilt by mp4seek (tested there); a file it can't cut is refused.
	if code, _ := get("mp4sample=x", ""); code != http.StatusBadRequest {
		t.Errorf("bad mp4sample: %d", code)
	}
	if code, _ := get("mp4sample=10", ""); code != http.StatusRequestedRangeNotSatisfiable {
		t.Errorf("mp4sample in a file that isn't MP4: %d", code)
	}
}

// A delivery counts file offsets: the file's own first bytes map to themselves,
// while a head built for the stream (M4A) maps to where the file's bytes start,
// so a stream cut inside it has sent none of the file's audio.
func TestSpliceFileOffset(t *testing.T) {
	own := &splice{prefix: make([]byte, 100), filePrefix: true, from: 700, end: 1000}
	built := &splice{prefix: make([]byte, 5000), from: 700, end: 1000}
	for _, c := range []struct {
		sp       *splice
		off, out int64
	}{
		{own, 0, 0},
		{own, 50, 50},
		{own, 100, 700},
		{own, 400, 1000},
		{built, 0, 700},
		{built, 4999, 700},
		{built, 5000, 700},
		{built, 5300, 1000},
	} {
		if got := c.sp.fileOffset(c.off); got != c.out {
			t.Errorf("prefix %d (own %v) at %d: %d, want %d", len(c.sp.prefix), c.sp.filePrefix, c.off, got, c.out)
		}
	}
}

// An M4A stream served from a sample on reports file offsets: a stream cut inside
// the rebuilt head has sent none of the file's audio, and a whole one reaches the
// end of the audio.
func TestSpliceMP4Delivery(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	ctx := context.Background()
	dir := t.TempDir()
	audio := filepath.Join(dir, "a.m4a")
	cmd := exec.Command("ffmpeg", "-nostdin", "-v", "error", "-y", "-f", "lavfi", "-i", "sine=d=3:r=48000",
		"-c:a", "aac", "-b:a", "64k", audio)
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(audio)
	if err != nil {
		t.Fatal(err)
	}
	const sample = 50
	head, from, end, err := mp4seek.Header(bytes.NewReader(data), int64(len(data)), sample)
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(ctx, filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.W.Exec(`INSERT INTO library_root(id, path, name) VALUES (1, ?, 'r')`, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := db.W.Exec(
		`INSERT INTO track(id, root_id, path, rel_dir, size, mtime, title, artist, duration_ms, codec,
		container, mime, lossless, added_at, updated_at) VALUES (7, 1, ?, '', ?, 0, 't', 'a', 3000, 'aac', 'mp4',
		'audio/mp4', 0, 0, 0)`,
		audio,
		len(data),
	); err != nil {
		t.Fatal(err)
	}
	got := make(chan Delivery, 1)
	mux := http.NewServeMux()
	mux.Handle(
		"/stream/{id}",
		&Handler{Library: library.New(db), Log: zerolog.Nop(), OnDone: func(d Delivery) { got <- d }},
	)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	get := func(rng string) ([]byte, Delivery) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, srv.URL+"/stream/7?s=x&n=1&mp4sample="+strconv.Itoa(sample), nil)
		if rng != "" {
			req.Header.Set("Range", rng)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		select {
		case d := <-got:
			return b, d
		case <-time.After(2 * time.Second):
			t.Fatal("no delivery reported")
		}
		return nil, Delivery{}
	}

	n := int64(len(head))
	want := append(append([]byte(nil), head...), data[from:end]...)
	if b, d := get(""); !bytes.Equal(b, want) || d.From != from || d.End() != end {
		t.Errorf("whole: %d bytes, delivery %+v, want from %d to %d", len(b), d, from, end)
	}
	if _, d := get(fmt.Sprintf("bytes=0-%d", n/2)); d.From != from || d.End() != from {
		t.Errorf("cut inside the head: %+v, want none of the file past %d", d, from)
	}
	if _, d := get(fmt.Sprintf("bytes=%d-%d", n-10, n+99)); d.From != from || d.End() != from+100 {
		t.Errorf("across the join: %+v, want %d to %d", d, from, from+100)
	}
}
