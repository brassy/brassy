// Package config loads brassyd configuration from defaults, a YAML file,
// BRASSY_* environment variables and command-line flags, in that order.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/knadh/koanf/parsers/yaml"
	"github.com/knadh/koanf/providers/confmap"
	"github.com/knadh/koanf/providers/file"
	"github.com/knadh/koanf/v2"

	"github.com/brassy/brassy/internal/netutil"
)

// EnvPrefix is the prefix of environment variables read by Load.
const EnvPrefix = "BRASSY_"

// Config is the full brassyd configuration.
type Config struct {
	ServerName       string   `koanf:"server_name"`
	MusicDirs        []string `koanf:"music_dirs"`
	DataDir          string   `koanf:"data_dir"`
	AdvertiseAddress string   `koanf:"advertise_address"`
	// LANOnly refuses clients outside the local network on every protocol: the streaming
	// and artwork routes, UPnP and Slimproto (including its CLI).
	LANOnly bool `koanf:"lan_only"`

	HTTP      HTTPConfig     `koanf:"http"`
	Log       LogConfig      `koanf:"log"`
	Scan      ScanConfig     `koanf:"scan"`
	UPnP      UPnPConfig     `koanf:"upnp"`
	Slimproto ToggleConfig   `koanf:"slimproto"`
	Subsonic  SubsonicConfig `koanf:"subsonic"`
	Auth      ToggleConfig   `koanf:"auth"`
	FFmpeg    FFmpegConfig   `koanf:"ffmpeg"`
	Playback  PlaybackConfig `koanf:"playback"`
}

// HTTPConfig configures the HTTP listener.
type HTTPConfig struct {
	Listen string `koanf:"listen"`
	// TrustedProxies are the IPs or CIDRs of reverse proxies whose X-Forwarded-For is believed
	// (see docs/AUTH.md). Empty means the client IP is always the TCP peer.
	TrustedProxies []string `koanf:"trusted_proxies"`
}

// LogConfig configures structured logging.
type LogConfig struct {
	Level  string `koanf:"level"`  // debug | info | warn | error
	Format string `koanf:"format"` // text | json
}

// ScanConfig configures the library scanner.
type ScanConfig struct {
	Watch               bool          `koanf:"watch"`
	Interval            time.Duration `koanf:"interval"`
	OnStart             bool          `koanf:"on_start"`
	SplitAlbumsByFolder bool          `koanf:"split_albums_by_folder"`
	ArtistSeparators    []string      `koanf:"artist_separators"`
}

// UPnPConfig configures the UPnP control point and MediaServer.
type UPnPConfig struct {
	Enabled     bool          `koanf:"enabled"`
	MediaServer bool          `koanf:"mediaserver"`
	SearchEvery time.Duration `koanf:"search_interval"`
	// Renderers are device description URLs to use in addition to SSDP discovery,
	// for networks where multicast does not get through.
	Renderers []string `koanf:"renderers"`
}

// ToggleConfig is a feature that can only be switched on or off.
type ToggleConfig struct {
	Enabled bool `koanf:"enabled"`
}

// SubsonicConfig configures the OpenSubsonic API under /rest. Clients log in with
// Username and Password (plain or token and salt), or with APIKey. With auth.enabled, they log
// in with accounts instead, and these credentials are ignored.
type SubsonicConfig struct {
	Enabled  bool   `koanf:"enabled"`
	Username string `koanf:"username"`
	Password string `koanf:"password"`
	APIKey   string `koanf:"api_key"`
}

// FFmpegConfig points at an optional ffmpeg binary.
type FFmpegConfig struct {
	Path string `koanf:"path"`
}

// PlaybackConfig configures the playback service.
type PlaybackConfig struct {
	// Restore controls whether persisted sessions are reloaded on start.
	Restore bool `koanf:"restore"`
}

// Defaults returns the built-in configuration.
func Defaults() map[string]any {
	return map[string]any{
		"server_name":                 "Brassy",
		"music_dirs":                  []string{},
		"data_dir":                    DefaultDataDir(),
		"advertise_address":           "",
		"lan_only":                    true,
		"http.listen":                 ":8080",
		"http.trusted_proxies":        []string{},
		"log.level":                   "info",
		"log.format":                  "text",
		"scan.watch":                  true,
		"scan.interval":               "6h",
		"scan.on_start":               true,
		"scan.split_albums_by_folder": false,
		"scan.artist_separators":      []string{},
		"upnp.enabled":                true,
		"upnp.mediaserver":            true,
		"upnp.search_interval":        "5m",
		"upnp.renderers":              []string{},
		"slimproto.enabled":           true,
		"subsonic.enabled":            false,
		"subsonic.username":           "",
		"subsonic.password":           "",
		"subsonic.api_key":            "",
		"auth.enabled":                false,
		"ffmpeg.path":                 "",
		"playback.restore":            true,
	}
}

// DefaultDataDir returns the platform's default data directory for brassyd.
func DefaultDataDir() string {
	home, _ := os.UserHomeDir()
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Application Support", "brassyd")
	}
	if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
		return filepath.Join(xdg, "brassyd")
	}
	return filepath.Join(home, ".local", "share", "brassyd")
}

// Options are the inputs to Load besides the environment.
type Options struct {
	// File is an optional YAML config path. A missing file is an error only when set explicitly.
	File string
	// Environ is the process environment, usually os.Environ().
	Environ []string
	// Overrides are values from command-line flags, keyed like the YAML file ("http.listen").
	Overrides map[string]any
}

// Load builds a Config from defaults, the config file, the environment and the overrides.
func Load(opts Options) (*Config, error) {
	k := koanf.New(".")
	if err := k.Load(confmap.Provider(Defaults(), "."), nil); err != nil {
		return nil, fmt.Errorf("load defaults: %w", err)
	}
	if opts.File != "" {
		if err := k.Load(file.Provider(expandHome(opts.File)), yaml.Parser()); err != nil {
			return nil, fmt.Errorf("load config file %s: %w", opts.File, err)
		}
	}
	if env := envMap(opts.Environ); len(env) > 0 {
		if err := k.Load(confmap.Provider(env, "."), nil); err != nil {
			return nil, fmt.Errorf("load environment: %w", err)
		}
	}
	if len(opts.Overrides) > 0 {
		if err := k.Load(confmap.Provider(opts.Overrides, "."), nil); err != nil {
			return nil, fmt.Errorf("load flags: %w", err)
		}
	}
	var c Config
	if err := k.UnmarshalWithConf("", &c, koanf.UnmarshalConf{Tag: "koanf"}); err != nil {
		return nil, fmt.Errorf("decode config: %w", err)
	}
	c.normalize()
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return &c, nil
}

// listKeys are config keys whose environment values are comma-separated lists.
var listKeys = map[string]bool{
	"music_dirs": true, "scan.artist_separators": true, "upnp.renderers": true, "http.trusted_proxies": true,
}

// envMap converts BRASSY_FOO__BAR=baz into {"foo.bar": "baz"}.
func envMap(environ []string) map[string]any {
	out := map[string]any{}
	for _, kv := range environ {
		name, val, ok := strings.Cut(kv, "=")
		if !ok || !strings.HasPrefix(name, EnvPrefix) {
			continue
		}
		key := strings.ToLower(strings.TrimPrefix(name, EnvPrefix))
		key = strings.ReplaceAll(key, "__", ".")
		if listKeys[key] {
			var items []string
			for p := range strings.SplitSeq(val, ",") {
				if p = strings.TrimSpace(p); p != "" {
					items = append(items, p)
				}
			}
			out[key] = items
			continue
		}
		out[key] = val
	}
	return out
}

func (c *Config) normalize() {
	c.DataDir = expandHome(c.DataDir)
	dirs := make([]string, 0, len(c.MusicDirs))
	seen := map[string]bool{}
	for _, d := range c.MusicDirs {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		d = expandHome(d)
		if abs, err := filepath.Abs(d); err == nil {
			d = abs
		}
		d = filepath.Clean(d)
		if !seen[d] {
			seen[d] = true
			dirs = append(dirs, d)
		}
	}
	c.MusicDirs = dirs
	c.Log.Level = strings.ToLower(c.Log.Level)
	c.Log.Format = strings.ToLower(c.Log.Format)
}

// Validate reports configuration errors.
func (c *Config) Validate() error {
	var errs []error
	if c.DataDir == "" {
		errs = append(errs, errors.New("data_dir must not be empty"))
	}
	if c.HTTP.Listen == "" {
		errs = append(errs, errors.New("http.listen must not be empty"))
	}
	switch c.Log.Level {
	case "trace", "debug", "info", "warn", "error":
	default:
		errs = append(errs, fmt.Errorf("log.level %q: want debug, info, warn or error", c.Log.Level))
	}
	switch c.Log.Format {
	case "text", "json":
	default:
		errs = append(errs, fmt.Errorf("log.format %q: want text or json", c.Log.Format))
	}
	if _, err := netutil.ParsePrefixes(c.HTTP.TrustedProxies); err != nil {
		errs = append(errs, fmt.Errorf("http.trusted_proxies: %w", err))
	}
	if c.Scan.Interval < 0 {
		errs = append(errs, errors.New("scan.interval must not be negative"))
	}
	// With auth.enabled, /rest logs in with accounts and the subsonic credentials are ignored.
	if s := c.Subsonic; s.Enabled && !c.Auth.Enabled && (s.Username == "" || s.Password == "") && s.APIKey == "" {
		errs = append(
			errs,
			errors.New(
				"subsonic.enabled needs subsonic.username and subsonic.password, or subsonic.api_key (or auth.enabled)",
			),
		)
	}
	return errors.Join(errs...)
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	return p
}
