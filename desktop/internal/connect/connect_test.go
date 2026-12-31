package connect

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brassy/player/slim"

	"github.com/brassy/brassy/desktop/internal/config"
)

const testMAC = "02:00:00:00:00:01"

// fixture is a connector with fake discovery and probe.
type fixture struct {
	c         *Connector
	path      string
	found     []slim.Server // what discovery returns
	searches  int
	down      map[string]bool // base URLs that don't answer the probe
	connected []config.Config
	alone     int // calls of the Spotify-only callback
}

func newFixture(t *testing.T, cfg config.Config, dirty bool) *fixture {
	t.Helper()
	f := &fixture{path: filepath.Join(t.TempDir(), "config.json"), down: map[string]bool{}}
	if cfg.MAC == "" {
		cfg.MAC = testMAC
	}
	if cfg.Port == 0 {
		cfg.Port = config.DefaultPort
	}
	discover := func(context.Context, netip.Addr) ([]slim.Server, error) {
		f.searches++
		return f.found, nil
	}
	f.c = New(t.Context(), f.path, cfg, dirty, discover, func(c config.Config) {
		f.connected = append(f.connected, c)
	}, func() { f.alone++ })
	f.c.probe = func(_ context.Context, base string) error {
		if f.down[base] {
			return errors.New("no Brassy server answers at " + base)
		}
		return nil
	}
	return f
}

func (f *fixture) saved(t *testing.T) (config.Config, bool) {
	t.Helper()
	c, fresh, err := config.Load(f.path)
	if err != nil {
		t.Fatal(err)
	}
	return c, !fresh
}

func TestSavedServerConnectsWithoutDiscovery(t *testing.T) {
	f := newFixture(t, config.Config{Server: "192.168.1.10", HTTP: "http://192.168.1.10:8080"}, false)
	if err := f.c.Connect(Request{}); err != nil {
		t.Fatal(err)
	}
	if f.searches != 0 {
		t.Errorf("discovery ran %d times with a saved server", f.searches)
	}
	if len(f.connected) != 1 || f.connected[0].HTTP != "http://192.168.1.10:8080" {
		t.Errorf("connected = %+v", f.connected)
	}
	if s := f.c.Status(); s.State != Connected {
		t.Errorf("status = %+v, want connected", s)
	}
	if _, ok := f.saved(t); ok {
		t.Error("an unchanged config was saved")
	}
	if err := f.c.Connect(Request{Search: true}); !errors.Is(err, ErrBusy) {
		t.Errorf("Connect once connected = %v, want ErrBusy", err)
	}
}

func TestSavedServerDownThenAnotherAddress(t *testing.T) {
	f := newFixture(t, config.Config{Server: "192.168.1.10", HTTP: "http://192.168.1.10:8080"}, false)
	f.down["http://192.168.1.10:8080"] = true

	if err := f.c.Connect(Request{}); err == nil {
		t.Fatal("Connect to a server that is down = nil")
	}
	s := f.c.Status()
	if s.State != Failed || !strings.Contains(s.Error, "no Brassy server answers") || s.Server != "192.168.1.10" {
		t.Errorf("status = %+v, want failed with the saved server", s)
	}
	if len(f.connected) != 0 {
		t.Error("connected was called after a failure")
	}

	if err := f.c.Connect(Request{Address: "http://192.168.1.20:8080"}); err != nil {
		t.Fatal(err)
	}
	got, ok := f.saved(t)
	if !ok || got.HTTP != "http://192.168.1.20:8080" || got.Server != "192.168.1.20" || got.MAC != testMAC {
		t.Errorf("saved = %+v, want the new server and the old MAC", got)
	}
}

func TestNothingFoundThenSearchAgain(t *testing.T) {
	f := newFixture(t, config.Config{}, true)
	if err := f.c.Connect(Request{}); err == nil {
		t.Fatal("Connect with nothing found = nil")
	}
	if s := f.c.Status(); s.State != Failed || s.Error != "no Brassy server answered on this network" {
		t.Errorf("status = %+v", s)
	}
	if _, ok := f.saved(t); ok {
		t.Error("config saved without a server")
	}

	f.found = []slim.Server{{Addr: netip.MustParseAddr("192.168.1.10"), JSONPort: 8080}}
	if err := f.c.Connect(Request{Search: true}); err != nil {
		t.Fatal(err)
	}
	if got, ok := f.saved(t); !ok || got.HTTP != "http://192.168.1.10:8080" {
		t.Errorf("saved = %+v, %v", got, ok)
	}
}

func TestSearchForgetsTheSavedServer(t *testing.T) {
	f := newFixture(t, config.Config{Server: "192.168.1.10", HTTP: "http://192.168.1.10:8080"}, false)
	f.found = []slim.Server{{Addr: netip.MustParseAddr("192.168.1.30"), JSONPort: 8080}}
	if err := f.c.Connect(Request{Search: true}); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.saved(t); got.Server != "192.168.1.30" || got.HTTP != "http://192.168.1.30:8080" {
		t.Errorf("saved = %+v, want the server found", got)
	}
}

func TestBadAddressKeepsTheConfig(t *testing.T) {
	f := newFixture(t, config.Config{Server: "192.168.1.10", HTTP: "http://192.168.1.10:8080"}, false)
	if err := f.c.Connect(Request{Address: "ftp://nope"}); err == nil {
		t.Fatal("Connect to ftp:// = nil")
	}
	if err := f.c.Connect(Request{}); err != nil {
		t.Fatalf("Connect to the saved server after a bad address: %v", err)
	}
	if f.connected[0].HTTP != "http://192.168.1.10:8080" {
		t.Errorf("connected to %q, want the saved server", f.connected[0].HTTP)
	}
}

func TestProbe(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			t.Errorf("probe asked for %s", r.URL.Path)
		}
		_, _ = io.WriteString(w, "ok\n")
	}))
	if err := Probe(t.Context(), up.URL+"/"); err != nil {
		t.Errorf("Probe of a running server: %v", err)
	}
	up.Close()
	if err := Probe(t.Context(), up.URL); err == nil {
		t.Error("Probe of a stopped server = nil")
	}

	for name, h := range map[string]http.HandlerFunc{
		"a 404":        http.NotFound,
		"an HTML page": func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "<!doctype html>ok") },
		"an empty 200": func(http.ResponseWriter, *http.Request) {},
		"an ok with another status": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, "ok\n")
		},
	} {
		other := httptest.NewServer(h)
		err := Probe(t.Context(), other.URL)
		if err == nil || !strings.Contains(err.Error(), "no Brassy server answers at "+other.URL) {
			t.Errorf("Probe of %s = %v", name, err)
		}
		other.Close()
	}
}

func TestHTTP(t *testing.T) {
	f := newFixture(t, config.Config{}, true)
	f.found = []slim.Server{{Addr: netip.MustParseAddr("192.168.1.10"), JSONPort: 8080}}
	srv := httptest.NewServer(f.c)
	t.Cleanup(srv.Close)

	get := func(path string) (int, string) {
		t.Helper()
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		var b strings.Builder
		_, _ = io.Copy(&b, resp.Body)
		return resp.StatusCode, b.String()
	}
	post := func(ctype, body string) int {
		t.Helper()
		resp, err := http.Post(srv.URL+"/desktop/connect", ctype, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}

	if code, body := get("/albums/1"); code != http.StatusOK || !strings.Contains(body, "Looking for a Brassy server") {
		t.Errorf("page: %d %q", code, body)
	}
	if code, body := get("/desktop/connect"); code != http.StatusOK || !strings.Contains(body, "Use Spotify only") {
		t.Errorf("GET /desktop/connect: %d %q", code, body)
	}
	if code, _ := get("/desktop/spotify-only"); code != http.StatusMethodNotAllowed {
		t.Errorf("GET /desktop/spotify-only: %d, want 405", code)
	}
	if code, _ := get("/desktop/nope"); code != http.StatusNotFound {
		t.Errorf("/desktop/nope: %d, want 404", code)
	}
	if code := post("text/plain", `{"search":true}`); code != http.StatusUnsupportedMediaType {
		t.Errorf("text/plain POST: %d, want 415", code)
	}
	if code := post("application/json", `{"search":true}`); code != http.StatusAccepted {
		t.Fatalf("POST: %d, want 202", code)
	}

	deadline := time.Now().Add(5 * time.Second)
	for {
		_, body := get("/desktop/status")
		var s Status
		if err := json.Unmarshal([]byte(body), &s); err != nil {
			t.Fatalf("status %q: %v", body, err)
		}
		if s.State == Connected {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("status = %+v, want connected", s)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if code := post("application/json", `{"search":true}`); code != http.StatusConflict {
		t.Errorf("POST once connected: %d, want 409", code)
	}
}

func TestSpotifyOnly(t *testing.T) {
	f := newFixture(t, config.Config{Server: "192.168.1.10", HTTP: "http://192.168.1.10:8080"}, false)
	f.down["http://192.168.1.10:8080"] = true
	if err := f.c.Connect(Request{}); err == nil {
		t.Fatal("connected to a server that is down")
	}
	for range 2 {
		if !f.c.SpotifyOnly() {
			t.Fatal("SpotifyOnly refused before a server is connected")
		}
	}
	if f.alone != 1 {
		t.Errorf("callback called %d times, want once", f.alone)
	}
	// A failed retry keeps the mode; a server that comes back ends it.
	if err := f.c.Connect(Request{}); err == nil || !f.c.Status().SpotifyOnly {
		t.Errorf("after a failed retry: %v, %+v", err, f.c.Status())
	}
	delete(f.down, "http://192.168.1.10:8080")
	if err := f.c.Connect(Request{}); err != nil {
		t.Fatal(err)
	}
	if s := f.c.Status(); s.State != Connected || s.SpotifyOnly {
		t.Errorf("status = %+v, want connected", s)
	}
	if f.c.SpotifyOnly() {
		t.Error("SpotifyOnly accepted once connected")
	}
}

func TestErrorPageEscapes(t *testing.T) {
	got := ErrorPage(`<script>x</script>`)
	if strings.Contains(got, "<script>x") || !strings.Contains(got, "&lt;script&gt;x") {
		t.Errorf("ErrorPage did not escape the message")
	}
	if strings.Contains(got, "/desktop/status") {
		t.Error("ErrorPage carries the connect script")
	}
}

func TestSentence(t *testing.T) {
	for in, want := range map[string]string{
		"":                 "",
		"port 1 is in use": "Port 1 is in use.",
		"another copy of Brassy is already running": "Another copy of Brassy is already running.",
		"already ends with a stop.":                 "Already ends with a stop.",
	} {
		if got := sentence(in); got != want {
			t.Errorf("sentence(%q) = %q, want %q", in, got, want)
		}
	}
}
