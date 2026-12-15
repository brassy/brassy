package config

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestLoadDefaults(t *testing.T) {
	c, err := Load(Options{})
	if err != nil {
		t.Fatal(err)
	}
	if c.HTTP.Listen != ":8080" {
		t.Errorf("listen = %q", c.HTTP.Listen)
	}
	if c.ServerName != "Brassy" {
		t.Errorf("server_name = %q, want Brassy", c.ServerName)
	}
	if c.Scan.Interval != 6*time.Hour {
		t.Errorf("scan.interval = %v", c.Scan.Interval)
	}
	if !c.UPnP.Enabled || !c.Scan.Watch || !c.LANOnly {
		t.Errorf("unexpected toggles: %+v", c)
	}
}

func TestDefaultDataDir(t *testing.T) {
	if got := filepath.Base(DefaultDataDir()); got != "brassyd" {
		t.Errorf("default data dir %q, want it to end in brassyd", DefaultDataDir())
	}
	if runtime.GOOS == "darwin" {
		return
	}
	xdg := t.TempDir()
	t.Setenv("XDG_DATA_HOME", xdg)
	if got, want := DefaultDataDir(), filepath.Join(xdg, "brassyd"); got != want {
		t.Errorf("with XDG_DATA_HOME, data dir = %q, want %q", got, want)
	}
}

func TestLoadPrecedence(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	yaml := "server_name: File\nmusic_dirs: [/path/to/music]\nhttp:\n  listen: \":9000\"\nscan:\n  interval: 1h\n  watch: false\n"
	if err := os.WriteFile(cfgPath, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(Options{
		File: cfgPath,
		Environ: []string{
			"BRASSY_HTTP__LISTEN=:9100",
			"BRASSY_SERVER_NAME=Env",
			"OTHER=1",
			"BRASSY_SCAN__WATCH=true",
		},
		Overrides: map[string]any{"server_name": "Flag"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.ServerName != "Flag" {
		t.Errorf("server_name = %q, want Flag", c.ServerName)
	}
	if c.HTTP.Listen != ":9100" {
		t.Errorf("listen = %q, want :9100", c.HTTP.Listen)
	}
	if c.Scan.Interval != time.Hour {
		t.Errorf("interval = %v", c.Scan.Interval)
	}
	if !c.Scan.Watch {
		t.Error("env should re-enable scan.watch")
	}
	if len(c.MusicDirs) != 1 || c.MusicDirs[0] != "/path/to/music" {
		t.Errorf("music_dirs = %v", c.MusicDirs)
	}
}

func TestEnvList(t *testing.T) {
	c, err := Load(Options{Environ: []string{"BRASSY_MUSIC_DIRS=/a, /b,/a"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(c.MusicDirs) != 2 || c.MusicDirs[0] != "/a" || c.MusicDirs[1] != "/b" {
		t.Errorf("music_dirs = %v", c.MusicDirs)
	}
}

func TestValidate(t *testing.T) {
	if _, err := Load(Options{Overrides: map[string]any{"log.level": "loud"}}); err == nil {
		t.Error("expected error for bad log level")
	}
	if _, err := Load(Options{File: "/nonexistent/config.yaml"}); err == nil {
		t.Error("expected error for a missing explicit config file")
	}
}

func TestSubsonicNeedsCredentials(t *testing.T) {
	if _, err := Load(Options{Environ: []string{"BRASSY_SUBSONIC__ENABLED=true"}}); err == nil {
		t.Error("subsonic without credentials should not load")
	}
	c, err := Load(Options{Environ: []string{
		"BRASSY_SUBSONIC__ENABLED=true", "BRASSY_SUBSONIC__USERNAME=admin",
		"BRASSY_SUBSONIC__PASSWORD=secret",
	}})
	if err != nil {
		t.Fatal(err)
	}
	if !c.Subsonic.Enabled || c.Subsonic.Username != "admin" || c.Subsonic.Password != "secret" {
		t.Errorf("subsonic = %+v", c.Subsonic)
	}
	if _, err := Load(
		Options{Environ: []string{"BRASSY_SUBSONIC__ENABLED=true", "BRASSY_SUBSONIC__API_KEY=k"}},
	); err != nil {
		t.Errorf("an API key alone should do: %v", err)
	}
	if _, err := Load(
		Options{Environ: []string{"BRASSY_SUBSONIC__ENABLED=true", "BRASSY_AUTH__ENABLED=true"}},
	); err != nil {
		t.Errorf("with accounts, subsonic needs no credentials: %v", err)
	}
}

func TestTrustedProxies(t *testing.T) {
	cfg, err := Load(Options{Overrides: map[string]any{"http.trusted_proxies": []string{"10.0.0.1", "fd00::/8"}}})
	if err != nil || len(cfg.HTTP.TrustedProxies) != 2 {
		t.Fatalf("Load = %v, %v", cfg, err)
	}
	if _, err := Load(Options{Overrides: map[string]any{"http.trusted_proxies": []string{"proxy.local"}}}); err == nil {
		t.Fatal("hostname accepted as a trusted proxy")
	}
}

func TestTrustedProxiesFromEnv(t *testing.T) {
	cfg, err := Load(Options{Environ: []string{"BRASSY_HTTP__TRUSTED_PROXIES=10.0.0.1, 172.16.0.0/12"}})
	if err != nil || len(cfg.HTTP.TrustedProxies) != 2 || cfg.HTTP.TrustedProxies[1] != "172.16.0.0/12" {
		t.Fatalf("Load = %+v, %v", cfg.HTTP, err)
	}
}
