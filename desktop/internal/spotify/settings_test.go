package spotify

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tallica/music-server/desktop/internal/soloist"
)

const testKey = "<soloist-api-key>"

func TestSettingsPathIsBesideConfig(t *testing.T) {
	got := SettingsPath(filepath.Join("/path/to", "musicd-desktop", "config.json"))
	if want := filepath.Join("/path/to", "musicd-desktop", "spotify.json"); got != want {
		t.Errorf("SettingsPath = %q, want %q", got, want)
	}
}

func TestSaveIsUserOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "musicd-desktop", SettingsFile)
	s := Settings{Soloist: SoloistSettings{Mode: soloist.ModeLaunch, APIKey: testKey}}
	if err := s.Save(path); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Errorf("mode %o, want 600", perm)
	}
	got, err := LoadSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != s {
		t.Errorf("loaded %+v, want %+v", got, s)
	}
	leftovers, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".*"))
	if len(leftovers) != 0 {
		t.Errorf("temp files left: %v", leftovers)
	}
}

func TestLoadMissingIsOff(t *testing.T) {
	got, err := LoadSettings(filepath.Join(t.TempDir(), SettingsFile))
	if err != nil {
		t.Fatal(err)
	}
	if got.Soloist.Mode != soloist.ModeOff {
		t.Errorf("mode %q, want off", got.Soloist.Mode)
	}
}

func TestLoadRefusesBadSettings(t *testing.T) {
	for name, body := range map[string]string{
		"not JSON":        "{",
		"unknown mode":    `{"soloist":{"mode":"stream"}}`,
		"connect no addr": `{"soloist":{"mode":"connect"}}`,
	} {
		path := filepath.Join(t.TempDir(), SettingsFile)
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadSettings(path); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestKeyIsNeverInAResponse(t *testing.T) {
	s, path := newService(t, Settings{Soloist: SoloistSettings{Mode: soloist.ModeLaunch, APIKey: testKey}})
	responses := []response{
		call(t, s, http.MethodGet, "/desktop/spotify/settings", ""),
		call(t, s, http.MethodGet, "/desktop/spotify/state", ""),
		call(t, s, http.MethodPut, "/desktop/spotify/settings", `{"soloist":{"mode":"launch"}}`),
		call(t, s, http.MethodPut, "/desktop/spotify/settings", `{"soloist":{"mode":"launch","apiKey":"<other-key>"}}`),
	}
	for i, r := range responses {
		if r.status != http.StatusOK {
			t.Fatalf("response %d: status %d: %s", i, r.status, r.body)
		}
		if strings.Contains(r.body, testKey) || strings.Contains(r.body, "<other-key>") || strings.Contains(r.body, `"apiKey"`) {
			t.Errorf("response %d has the key: %s", i, r.body)
		}
	}
	var v settingsView
	decode(t, responses[0], &v)
	if !v.Soloist.HasAPIKey {
		t.Error("hasApiKey false with a saved key")
	}
	if saved := load(t, path); saved.Soloist.APIKey != "<other-key>" {
		t.Errorf("saved key %q, want the new one", saved.Soloist.APIKey)
	}
}

func TestOmittedKeyKeepsTheSavedOne(t *testing.T) {
	s, path := newService(t, Settings{Soloist: SoloistSettings{Mode: soloist.ModeLaunch, APIKey: testKey}})
	for _, tc := range []struct {
		body, want string
	}{
		{`{"soloist":{"mode":"launch","path":"/path/to/soloist"}}`, testKey},
		{`{"soloist":{"mode":"off","apiKey":null}}`, testKey},
		{`{"soloist":{"mode":"launch","apiKey":"  <new-key>  "}}`, "<new-key>"},
		{`{"soloist":{"mode":"launch","apiKey":""}}`, ""},
	} {
		if r := call(t, s, http.MethodPut, "/desktop/spotify/settings", tc.body); r.status != http.StatusOK {
			t.Fatalf("%s: status %d: %s", tc.body, r.status, r.body)
		}
		if got := load(t, path).Soloist.APIKey; got != tc.want {
			t.Errorf("after %s: key %q, want %q", tc.body, got, tc.want)
		}
	}
}

func TestDefaultDeviceNameIsNotSaved(t *testing.T) {
	s, path := newService(t, Settings{})
	var v settingsView
	decode(t, call(t, s, http.MethodGet, "/desktop/spotify/settings", ""), &v)
	if v.Soloist.DeviceName != testDeviceName {
		t.Errorf("deviceName %q, want the default %q", v.Soloist.DeviceName, testDeviceName)
	}
	call(t, s, http.MethodPut, "/desktop/spotify/settings", `{"soloist":{"mode":"launch","deviceName":"`+testDeviceName+`"}}`)
	if got := load(t, path).Soloist.DeviceName; got != "" {
		t.Errorf("saved deviceName %q, want none", got)
	}
	call(t, s, http.MethodPut, "/desktop/spotify/settings", `{"soloist":{"mode":"launch","deviceName":" Study "}}`)
	if got := load(t, path).Soloist.DeviceName; got != "Study" {
		t.Errorf("saved deviceName %q, want Study", got)
	}
	decode(t, call(t, s, http.MethodGet, "/desktop/spotify/settings", ""), &v)
	if v.Soloist.DeviceName != "Study" {
		t.Errorf("deviceName %q, want Study", v.Soloist.DeviceName)
	}
}

func TestBadSettingsAreRefusedAndNotSaved(t *testing.T) {
	saved := Settings{Soloist: SoloistSettings{Mode: soloist.ModeConnect, Addr: "127.0.0.1:1"}}
	s, path := newService(t, saved)
	for _, body := range []string{
		`{}`,
		`{"soloist":{"mode":"stream"}}`,
		`{"soloist":{"mode":"connect"}}`,
		`{"soloist":{"mode":"connect","addr":"  "}}`,
		`{"soloist":{"mode":"connect","addr":"192.168.1.10"}}`,
		`{"soloist":{"mode":"connect","addr":":9000"}}`,
		`{"soloist":{"mode":"connect","addr":"192.168.1.10:0"}}`,
		`{"soloist":{"mode":"connect","addr":"192.168.1.10:http"}}`,
		`{"soloist":{"mode":"launch","apiKey":"two words"}}`,
		`{"soloist":{"mode":"launch","apiKey":"` + strings.Repeat("k", maxAPIKeyLen+1) + `"}}`,
	} {
		if r := call(t, s, http.MethodPut, "/desktop/spotify/settings", body); r.status != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", body, r.status)
		}
	}
	if got := load(t, path); got != saved {
		t.Errorf("saved %+v, want %+v", got, saved)
	}
}

func load(t *testing.T, path string) Settings {
	t.Helper()
	s, err := LoadSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSoloistVolumeIsKept(t *testing.T) {
	s, path := newService(t, Settings{Soloist: SoloistSettings{Mode: soloist.ModeLaunch, APIKey: testKey}})
	s.mu.Lock()
	runner := s.runner
	s.mu.Unlock()

	s.keepVolume(37)
	if v := load(t, path).Soloist.Volume; v == nil || *v != 37 {
		t.Fatalf("saved volume = %v, want 37", v)
	}
	s.mu.Lock()
	same := s.runner == runner
	cfg := s.runnerConfig()
	s.mu.Unlock()
	if !same {
		t.Error("saving the volume replaced the runner")
	}
	if v := cfg.InitialVolume; v == nil || *v != 37 {
		t.Errorf("next launch's volume = %v, want 37", v)
	}

	// Other Soloist settings changes keep it.
	if r := call(t, s, http.MethodPut, "/desktop/spotify/settings", `{"soloist":{"mode":"launch","path":"/path/to/soloist"}}`); r.status != http.StatusOK {
		t.Fatalf("status %d: %s", r.status, r.body)
	}
	if v := load(t, path).Soloist.Volume; v == nil || *v != 37 {
		t.Errorf("volume after a settings change = %v, want 37", v)
	}

	// A Soloist the app doesn't launch doesn't set it.
	if r := call(t, s, http.MethodPut, "/desktop/spotify/settings", `{"soloist":{"mode":"connect","addr":"127.0.0.1:1"}}`); r.status != http.StatusOK {
		t.Fatalf("status %d: %s", r.status, r.body)
	}
	s.keepVolume(80)
	if v := load(t, path).Soloist.Volume; v == nil || *v != 37 {
		t.Errorf("volume after a connected Soloist's report = %v, want 37", v)
	}
}

func TestLoadDropsVolumeOutOfRange(t *testing.T) {
	path := filepath.Join(t.TempDir(), SettingsFile)
	for _, v := range []int{-1, 101} {
		if err := (Settings{Soloist: SoloistSettings{Mode: soloist.ModeLaunch, Volume: &v}}).Save(path); err != nil {
			t.Fatal(err)
		}
		s, err := LoadSettings(path)
		if err != nil {
			t.Fatalf("volume %d: %v", v, err)
		}
		if s.Soloist.Volume != nil {
			t.Errorf("volume %d loaded as %d, want none", v, *s.Soloist.Volume)
		}
	}
}
