package config

import (
	"os"
	"path/filepath"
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
	if c.Scan.Interval != 6*time.Hour {
		t.Errorf("scan.interval = %v", c.Scan.Interval)
	}
	if !c.UPnP.Enabled || !c.Scan.Watch || !c.LANOnly {
		t.Errorf("unexpected toggles: %+v", c)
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
		File:      cfgPath,
		Environ:   []string{"MUSICD_HTTP__LISTEN=:9100", "MUSICD_SERVER_NAME=Env", "OTHER=1", "MUSICD_SCAN__WATCH=true"},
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
	c, err := Load(Options{Environ: []string{"MUSICD_MUSIC_DIRS=/a, /b,/a"}})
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
	if _, err := Load(Options{Environ: []string{"MUSICD_SUBSONIC__ENABLED=true"}}); err == nil {
		t.Error("subsonic without credentials should not load")
	}
	c, err := Load(Options{Environ: []string{"MUSICD_SUBSONIC__ENABLED=true", "MUSICD_SUBSONIC__USERNAME=admin",
		"MUSICD_SUBSONIC__PASSWORD=secret"}})
	if err != nil {
		t.Fatal(err)
	}
	if !c.Subsonic.Enabled || c.Subsonic.Username != "admin" || c.Subsonic.Password != "secret" {
		t.Errorf("subsonic = %+v", c.Subsonic)
	}
	if _, err := Load(Options{Environ: []string{"MUSICD_SUBSONIC__ENABLED=true", "MUSICD_SUBSONIC__API_KEY=k"}}); err != nil {
		t.Errorf("an API key alone should do: %v", err)
	}
}
