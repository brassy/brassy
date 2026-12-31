// Package connect finds the Brassy the desktop app plays from, and serves the page the window
// shows until it is found: what the app is trying, why it failed, and a field for an address.
package connect

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/brassy/brassy/desktop/internal/config"
)

// probeTimeout is how long Brassy has to answer the check that it is running.
const probeTimeout = 3 * time.Second

// State is where the connector is.
type State string

const (
	// Searching means a server is being looked for, or checked.
	Searching State = "searching"
	// Failed means the last attempt found no server that answers.
	Failed State = "failed"
	// Connected means the app plays from Status.Server; it stays so until the app quits.
	Connected State = "connected"
)

// Status is what the page shows.
type Status struct {
	State State `json:"state"`
	// Server is the address being tried or used, or empty while searching the whole network.
	Server string `json:"server,omitempty"`
	// Error says why the last attempt failed.
	Error string `json:"error,omitempty"`
	// SpotifyOnly means the UI shows without a server until one is connected.
	SpotifyOnly bool `json:"spotifyOnly,omitempty"`
}

// Request is one attempt to connect.
type Request struct {
	// Address is a host, host:port or http(s):// URL. Empty means the saved server.
	Address string `json:"address"`
	// Search ignores the saved server and searches the network.
	Search bool `json:"search"`
}

// Connector holds the config and the connection state. Once connected it stays connected.
type Connector struct {
	ctx       context.Context
	path      string
	discover  config.Discover
	probe     func(ctx context.Context, base string) error
	connected func(config.Config)
	alone     func()

	mu     sync.Mutex
	cfg    config.Config
	dirty  bool // cfg differs from the saved file
	busy   bool // an attempt is running
	status Status
}

// New returns a connector that starts from cfg and saves to path once connected, if dirty or if
// connecting changed cfg. connected is called once, with the config it connected with, and alone
// once Spotify only is chosen. ctx bounds every attempt.
func New(ctx context.Context, path string, cfg config.Config, dirty bool, discover config.Discover,
	connected func(config.Config), alone func(),
) *Connector {
	return &Connector{
		ctx: ctx, path: path, discover: discover, probe: Probe, connected: connected, alone: alone,
		cfg: cfg, dirty: dirty, status: Status{State: Searching, Server: cfg.Server},
	}
}

// ErrBusy means an attempt is already running, or the connector is connected.
var ErrBusy = errors.New("already connecting or connected")

// Status returns the current status.
func (c *Connector) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.status
}

// Connect makes one attempt and returns its error, or ErrBusy if one is already running or the
// connector is connected.
func (c *Connector) Connect(r Request) error {
	next, err := c.begin(r)
	if err != nil {
		return err
	}
	return c.finish(next, r)
}

// begin marks an attempt as running and returns the config it starts from.
func (c *Connector) begin(r Request) (config.Config, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.busy || c.status.State == Connected {
		return config.Config{}, ErrBusy
	}
	c.busy = true
	c.status = Status{State: Searching, Server: c.cfg.Server, SpotifyOnly: c.status.SpotifyOnly}
	if r.Search {
		c.status.Server = ""
	} else if a := strings.TrimSpace(r.Address); a != "" {
		c.status.Server = a
	}
	return c.cfg, nil
}

// finish runs the attempt that begin started and records its outcome.
func (c *Connector) finish(next config.Config, r Request) error {
	err := c.attempt(&next, r)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.busy = false
	if err != nil {
		c.status = Status{
			State: Failed, Server: c.status.Server, Error: err.Error(), SpotifyOnly: c.status.SpotifyOnly,
		}
		log.Warn().Err(err).Msg("server not found")
		return err
	}
	c.cfg, c.dirty = next, false
	c.status = Status{State: Connected, Server: next.HTTP}
	c.connected(next)
	return nil
}

// attempt applies r to cfg, finds the server and checks that it answers. It saves cfg on success.
func (c *Connector) attempt(cfg *config.Config, r Request) error {
	changed := c.dirty
	switch a := strings.TrimSpace(r.Address); {
	case r.Search:
		changed = changed || cfg.Server != "" || cfg.HTTP != ""
		cfg.Server, cfg.HTTP = "", ""
	case a != "":
		var o config.Overrides
		if strings.Contains(a, "://") {
			o.HTTP = a
		} else {
			o.Server = a
		}
		applied, err := cfg.Apply(o)
		if err != nil {
			return err
		}
		changed = changed || applied
	}
	resolved, err := cfg.Resolve(c.ctx, c.discover)
	if errors.Is(err, config.ErrNoServer) {
		return errors.New("no Brassy server answered on this network")
	}
	if err != nil {
		return err
	}
	if err := c.probe(c.ctx, cfg.HTTP); err != nil {
		return err
	}
	if changed || resolved {
		if err := cfg.Save(c.path); err != nil {
			return fmt.Errorf("cannot save the settings: %w", err)
		}
	}
	return nil
}

// Probe checks that a Brassy server answers at base, its http(s)://host:port URL.
func Probe(ctx context.Context, base string) error {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+"/healthz", nil)
	if err != nil {
		return err
	}
	noServer := fmt.Errorf("no Brassy server answers at %s", base)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return noServer
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16))
	if err != nil || resp.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != "ok" {
		return noServer
	}
	return nil
}

// SpotifyOnly shows the UI without a server; it reports false once connected.
func (c *Connector) SpotifyOnly() bool {
	c.mu.Lock()
	if c.status.State == Connected {
		c.mu.Unlock()
		return false
	}
	first := !c.status.SpotifyOnly
	c.status.SpotifyOnly = true
	c.mu.Unlock()
	if first {
		c.alone()
	}
	return true
}

// ServeHTTP serves the /desktop/ routes, and the page at every other path, which the proxy sends
// here only before a connection or Spotify-only mode.
func (c *Connector) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/desktop/status":
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(c.Status())
	case "/desktop/connect":
		if r.Method == http.MethodGet {
			servePage(w, "")
			return
		}
		c.serveConnect(w, r)
	case "/desktop/spotify-only":
		c.serveSpotifyOnly(w, r)
	default:
		if strings.HasPrefix(r.URL.Path, "/desktop/") {
			http.NotFound(w, r)
			return
		}
		servePage(w, "")
	}
}

func (c *Connector) serveSpotifyOnly(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !c.SpotifyOnly() {
		http.Error(w, "already connected", http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (c *Connector) serveConnect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// A JSON body can't come from a plain form on another site.
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/json" {
		http.Error(w, "want application/json", http.StatusUnsupportedMediaType)
		return
	}
	var req Request
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	next, err := c.begin(req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	go func() { _ = c.finish(next, req) }()
	w.WriteHeader(http.StatusAccepted)
}
