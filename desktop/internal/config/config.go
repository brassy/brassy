// Package config holds the desktop app's saved settings: the musicd it plays from, the player's
// name and id, and the loopback port of the proxy.
package config

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/tallica/music-client/slim"
)

// DefaultPort is the proxy's loopback port when none is saved.
const DefaultPort = 47800

// Config is the saved settings. Server and HTTP are empty until a server is found or given.
type Config struct {
	// Server is the musicd host, or host:port, for Slimproto.
	Server string `json:"server,omitempty"`
	// HTTP is musicd's base URL, http(s)://host:port.
	HTTP string `json:"http,omitempty"`
	// Name is the player name; empty means the computer's name.
	Name string `json:"name,omitempty"`
	// MAC is the player id, a locally administered unicast address.
	MAC string `json:"mac"`
	// Port is the proxy's loopback port.
	Port int `json:"port"`
}

// Overrides are the values given as flags. Empty or zero fields leave the saved value alone.
type Overrides struct {
	Server string
	HTTP   string
	Name   string
	Port   int
}

// Path returns where the config is saved: musicd-desktop/config.json in the user's config
// directory.
func Path() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "musicd-desktop", "config.json"), nil
}

// ErrRunning means another copy of the app holds the lock.
var ErrRunning = errors.New("musicd desktop is already running")

// Lock takes the lock that lets one copy of the app run at a time: an exclusive flock on the file
// lock beside the config at path, whatever port each copy uses. The lock is held until the file
// is closed or the process exits. A lock held elsewhere gives ErrRunning.
func Lock(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	name := filepath.Join(filepath.Dir(path), "lock")
	f, err := os.OpenFile(name, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrRunning
		}
		return nil, fmt.Errorf("lock %s: %w", name, err)
	}
	return f, nil
}

// Load reads the config at path. A missing file gives a new config with a new MAC. A missing port
// is set to DefaultPort. changed reports either, so the caller saves it. A file that can't be read
// or parsed, or has no valid MAC, is an error, never a fresh config, so the player keeps its id.
func Load(path string) (c Config, changed bool, err error) {
	b, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		c.MAC = newMAC().String()
		changed = true
	case err != nil:
		return Config{}, false, err
	default:
		if err := json.Unmarshal(b, &c); err != nil {
			return Config{}, false, fmt.Errorf("%s: %w", path, err)
		}
	}
	if c.Port == 0 {
		c.Port = DefaultPort
		changed = true
	}
	if err := c.validate(); err != nil {
		return Config{}, false, fmt.Errorf("%s: %w", path, err)
	}
	return c, changed, nil
}

// Apply sets the given overrides and reports whether any changed the config. A new Server without
// HTTP clears the saved HTTP, and a new HTTP without Server clears the saved Server, so that
// Resolve finds the other one for the new server rather than keeping the old one's.
func (c *Config) Apply(o Overrides) (changed bool, err error) {
	next := *c
	server, http := strings.TrimSpace(o.Server), strings.TrimRight(strings.TrimSpace(o.HTTP), "/")
	if server != "" && !sameServer(server, c.Server) {
		next.Server = server
		if http == "" {
			next.HTTP = ""
		}
	}
	if http != "" && http != c.HTTP {
		next.HTTP = http
		if server == "" {
			next.Server = ""
		}
	}
	if s := strings.TrimSpace(o.Name); s != "" {
		next.Name = s
	}
	if o.Port != 0 {
		next.Port = o.Port
	}
	if err := next.validate(); err != nil {
		return false, err
	}
	changed = next != *c
	*c = next
	return changed, nil
}

// Save writes the config to path, readable by the user only.
func (c Config) Save(path string) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return WriteFile(path, append(b, '\n'))
}

// WriteFile replaces the file at path with data, readable by the user only. It writes a temp file
// beside it and renames it, so the file is never seen half-written.
func WriteFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// sameServer reports whether two Server values name the same host and Slimproto port, so that
// "host" and "host:3483" match.
func sameServer(a, b string) bool {
	return withPort(a) == withPort(b)
}

func withPort(s string) string {
	if _, _, err := net.SplitHostPort(s); err == nil {
		return s
	}
	return net.JoinHostPort(s, strconv.Itoa(slim.Port))
}

// HardwareAddr returns the player id as an address.
func (c Config) HardwareAddr() net.HardwareAddr {
	mac, _ := net.ParseMAC(c.MAC)
	return mac
}

func (c Config) validate() error {
	if mac, err := net.ParseMAC(c.MAC); err != nil || len(mac) != 6 {
		return fmt.Errorf("mac %q is not a 6-byte address", c.MAC)
	}
	if c.Port < 1 || c.Port > 65535 {
		return fmt.Errorf("port %d is out of range", c.Port)
	}
	if c.HTTP != "" {
		if _, err := ParseHTTP(c.HTTP); err != nil {
			return err
		}
	}
	return nil
}

// ParseHTTP parses musicd's base URL, which must be http or https with a host and no path.
func ParseHTTP(s string) (*url.URL, error) {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.User != nil {
		return nil, fmt.Errorf("http %q is not an http(s)://host:port URL", s)
	}
	return u, nil
}

// newMAC returns a random unicast, locally administered address.
func newMAC() net.HardwareAddr {
	mac := make(net.HardwareAddr, 6)
	_, _ = rand.Read(mac)
	mac[0] = mac[0]&^0x01 | 0x02
	return mac
}
