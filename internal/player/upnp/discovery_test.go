package upnp_test

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/tallica/music-server/internal/playback"
	"github.com/tallica/music-server/internal/player/upnp"
	"github.com/tallica/music-server/internal/player/upnp/upnptest"
	"github.com/tallica/music-server/internal/store"
)

func TestStartupRetryFindsKnownRenderer(t *testing.T) {
	if testing.Short() {
		t.Skip("waits for two SSDP search windows")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	fake := upnptest.New(upnptest.Options{})
	defer fake.Close()

	// The renderer was seen in an earlier run, so it is known but offline.
	reg := playback.NewRegistry(db, nil, zerolog.Nop())
	if err := reg.Ensure(ctx, playback.PlayerInfo{ID: fake.UDN, Name: "Known", Driver: "upnp"}); err != nil {
		t.Fatal(err)
	}

	// The first description fetch fails, as if the renderer were busy when musicd started.
	target, _ := url.Parse(fake.URL)
	rp := httputil.NewSingleHostReverseProxy(target)
	var fetches atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/desc.xml" && fetches.Add(1) == 1 {
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return
		}
		rp.ServeHTTP(w, r)
	}))
	defer proxy.Close()

	drv := upnp.NewDriver(upnp.Options{
		Log: zerolog.Nop(), Registry: reg, Mux: http.NewServeMux(), DisableListen: true,
		Interfaces:     []net.IP{net.IPv4(127, 0, 0, 1)},
		Static:         []string{proxy.URL + "/desc.xml"},
		SearchInterval: time.Hour,
		StartupRetries: []time.Duration{100 * time.Millisecond},
	})
	done := make(chan struct{})
	go func() {
		_ = drv.Run(ctx)
		close(done)
	}()
	defer func() {
		cancel()
		<-done
	}()

	deadline := time.Now().Add(15 * time.Second)
	for {
		if d, _ := reg.Get(fake.UDN); d.Online {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("renderer not online after the startup retry (description fetches: %d)", fetches.Load())
		}
		time.Sleep(20 * time.Millisecond)
	}
	if n := fetches.Load(); n < 2 {
		t.Errorf("description fetches = %d, want a failed one and a retry", n)
	}
}
