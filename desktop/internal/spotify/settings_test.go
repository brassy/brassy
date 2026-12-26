package spotify

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/brassy/brassy/desktop/internal/soloist"
)

const testKey = "<soloist-api-key>"

// testSecretsKey stands in for this Mac's key (secrets.MachineKey).
var testSecretsKey = bytes.Repeat([]byte{7}, 32)

func TestSettingsPathIsBesideConfig(t *testing.T) {
	got := SettingsPath(filepath.Join("/path/to", "Brassy", "config.json"))
	if want := filepath.Join("/path/to", "Brassy", "spotify.json"); got != want {
		t.Errorf("SettingsPath = %q, want %q", got, want)
	}
}

func TestSaveIsUserOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Brassy", SettingsFile)
	s := Settings{Soloist: SoloistSettings{Mode: soloist.ModeLaunch, APIKey: testKey}}
	if err := s.Save(path, testSecretsKey); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Errorf("mode %o, want 600", perm)
	}
	got, _, err := LoadSettings(path, testSecretsKey)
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
	got, _, err := LoadSettings(filepath.Join(t.TempDir(), SettingsFile), testSecretsKey)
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
		if _, _, err := LoadSettings(path, testSecretsKey); err == nil {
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
		if strings.Contains(r.body, testKey) || strings.Contains(r.body, "<other-key>") ||
			strings.Contains(r.body, `"apiKey"`) {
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
	call(
		t,
		s,
		http.MethodPut,
		"/desktop/spotify/settings",
		`{"soloist":{"mode":"launch","deviceName":"`+testDeviceName+`"}}`,
	)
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
	s, _, err := LoadSettings(path, testSecretsKey)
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
	if r := call(
		t,
		s,
		http.MethodPut,
		"/desktop/spotify/settings",
		`{"soloist":{"mode":"launch","path":"/path/to/soloist"}}`,
	); r.status != http.StatusOK {
		t.Fatalf("status %d: %s", r.status, r.body)
	}
	if v := load(t, path).Soloist.Volume; v == nil || *v != 37 {
		t.Errorf("volume after a settings change = %v, want 37", v)
	}

	// A Soloist the app doesn't launch doesn't set it.
	if r := call(
		t,
		s,
		http.MethodPut,
		"/desktop/spotify/settings",
		`{"soloist":{"mode":"connect","addr":"127.0.0.1:1"}}`,
	); r.status != http.StatusOK {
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
		if err := (Settings{Soloist: SoloistSettings{Mode: soloist.ModeLaunch, Volume: &v}}).Save(
			path,
			testSecretsKey,
		); err != nil {
			t.Fatal(err)
		}
		s, _, err := LoadSettings(path, testSecretsKey)
		if err != nil {
			t.Fatalf("volume %d: %v", v, err)
		}
		if s.Soloist.Volume != nil {
			t.Errorf("volume %d loaded as %d, want none", v, *s.Soloist.Volume)
		}
	}
}

// secretSettings has both secrets, an API key and a sign-in.
func secretSettings() Settings {
	return Settings{
		Soloist: SoloistSettings{Mode: soloist.ModeLaunch, APIKey: testKey},
		Account: AccountSettings{ClientID: "<client-id>", Token: &oauth2.Token{
			AccessToken:  "<access-token>",
			RefreshToken: "<refresh-token>",
			Expiry:       time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		}, Scopes: "user-read-playback-state user-library-read"},
	}
}

// checkNoSecrets fails when the file at path holds a secret of secretSettings in plain text.
func checkNoSecrets(t *testing.T, path string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{testKey, "<access-token>", "<refresh-token>", `"apiKey"`, `"token"`} {
		if strings.Contains(string(raw), secret) {
			t.Errorf("the file has %s in plain text:\n%s", secret, raw)
		}
	}
}

func TestSavedFileHasNoSecrets(t *testing.T) {
	path := filepath.Join(t.TempDir(), SettingsFile)
	want := secretSettings()
	if err := want.Save(path, testSecretsKey); err != nil {
		t.Fatal(err)
	}
	checkNoSecrets(t, path)
	got, migrate, err := LoadSettings(path, testSecretsKey)
	if err != nil {
		t.Fatal(err)
	}
	if migrate {
		t.Error("a sealed file wants migrating")
	}
	if got.Soloist != want.Soloist || got.Account.ClientID != want.Account.ClientID ||
		got.Account.Scopes != want.Account.Scopes ||
		got.Account.Token == nil ||
		*got.Account.Token != *want.Account.Token {
		t.Errorf("loaded %+v, want %+v", got, want)
	}
}

func TestPlaintextFileIsMigrated(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, SettingsFile)
	old := `{"soloist":{"mode":"off","apiKey":"` + testKey + `"},"account":{"clientId":"<client-id>",` +
		`"token":{"access_token":"<access-token>","refresh_token":"<refresh-token>","expiry":"2026-01-01T00:00:00Z"}}}`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	got, migrate, err := LoadSettings(path, testSecretsKey)
	if err != nil {
		t.Fatal(err)
	}
	if !migrate {
		t.Error("a plain-text file doesn't want migrating")
	}
	if got.Soloist.APIKey != testKey || got.Account.Token == nil ||
		got.Account.Token.RefreshToken != "<refresh-token>" {
		t.Fatalf("loaded %+v, want the plain-text secrets", got)
	}

	s, err := New(context.Background(), Options{
		SettingsPath: path, DataDir: filepath.Join(dir, "soloist"),
		DefaultDeviceName: testDeviceName, SecretsKey: testSecretsKey,
	})
	if err != nil {
		t.Fatal(err)
	}
	s.Stop()
	checkNoSecrets(t, path)
	after, migrate, err := LoadSettings(path, testSecretsKey)
	if err != nil {
		t.Fatal(err)
	}
	if migrate || after.Soloist.APIKey != testKey || after.Account.Token == nil ||
		after.Account.Token.RefreshToken != "<refresh-token>" {
		t.Errorf("after New: migrate %v, loaded %+v, want the sealed secrets", migrate, after)
	}
}

func TestOtherMachineLoadsDisconnected(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, SettingsFile)
	if err := secretSettings().Save(path, testSecretsKey); err != nil {
		t.Fatal(err)
	}
	otherKey := bytes.Repeat([]byte{8}, 32)
	s, err := New(context.Background(), Options{
		SettingsPath: path, DataDir: filepath.Join(dir, "soloist"),
		DefaultDeviceName: testDeviceName, SecretsKey: otherKey,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Stop)
	s.mu.Lock()
	got := s.settings
	s.mu.Unlock()
	if got.Soloist.APIKey != "" || got.Account.Token != nil {
		t.Errorf("loaded key %q and token %+v on another Mac, want neither", got.Soloist.APIKey, got.Account.Token)
	}
	if got.Account.ClientID != "<client-id>" || got.Soloist.Mode != soloist.ModeLaunch {
		t.Errorf("loaded %+v, want the plain settings kept", got)
	}
}

func TestUnopenedSecretsAreKept(t *testing.T) {
	otherKey := bytes.Repeat([]byte{8}, 32)
	for name, key := range map[string][]byte{"no key": nil, "other key": otherKey} {
		path := filepath.Join(t.TempDir(), SettingsFile)
		want := secretSettings()
		if err := want.Save(path, testSecretsKey); err != nil {
			t.Fatal(err)
		}
		got, _, err := LoadSettings(path, key)
		if err != nil {
			t.Fatal(err)
		}
		vol := 40
		got.Soloist.Volume = &vol
		if err := got.Save(path, key); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		back := load(t, path)
		if back.Soloist.APIKey != testKey || back.Account.Token == nil || back.Soloist.Volume == nil {
			t.Errorf("%s: reloaded with this Mac's key: %+v, want the secrets and the volume", name, back)
		}

		// New secrets replace the box.
		got.Soloist.APIKey = "<new-key>"
		if err := got.Save(path, otherKey); err != nil {
			t.Fatal(err)
		}
		if after, _, err := LoadSettings(
			path,
			otherKey,
		); err != nil || after.Soloist.APIKey != "<new-key>" ||
			after.Account.Token != nil {
			t.Errorf("%s: after new secrets: %+v, %v, want only the new key", name, after, err)
		}
	}
}

func TestChangedSecretsDropTheUnopenedBox(t *testing.T) {
	otherKey := bytes.Repeat([]byte{8}, 32)
	type req struct{ method, path, body string }
	for name, tc := range map[string]struct {
		key  []byte
		reqs []req
		kept bool
	}{
		"client ID change": {nil, []req{{http.MethodPut, "/desktop/spotify/settings", `{"account":{"clientId":"<other-id>"}}`}}, false},
		"key set, then cleared": {otherKey, []req{
			{http.MethodPut, "/desktop/spotify/settings", `{"soloist":{"mode":"launch","apiKey":"<new-key>"}}`},
			{http.MethodPut, "/desktop/spotify/settings", `{"soloist":{"mode":"launch","apiKey":""}}`},
		}, false},
		// Nothing in memory to clear: the secrets stay as they are.
		"empty key cleared":           {nil, []req{{http.MethodPut, "/desktop/spotify/settings", `{"soloist":{"mode":"launch","apiKey":""}}`}}, true},
		"disconnect while not signed": {nil, []req{{http.MethodDelete, "/desktop/spotify/account", "{}"}}, true},
	} {
		dir := t.TempDir()
		path := filepath.Join(dir, SettingsFile)
		if err := secretSettings().Save(path, testSecretsKey); err != nil {
			t.Fatal(err)
		}
		s, err := New(context.Background(), Options{
			SettingsPath: path, DataDir: filepath.Join(dir, "soloist"),
			DefaultDeviceName: testDeviceName, SecretsKey: tc.key,
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range tc.reqs {
			if got := call(t, s, r.method, r.path, r.body); got.status >= 300 {
				t.Fatalf("%s: %s %s: status %d: %s", name, r.method, r.path, got.status, got.body)
			}
		}
		s.Stop()
		got := load(t, path)
		if kept := got.Soloist.APIKey == testKey && got.Account.Token != nil; kept != tc.kept {
			t.Errorf("%s: this Mac's key opens key %q and token %+v, want the old secrets kept: %v",
				name, got.Soloist.APIKey, got.Account.Token, tc.kept)
		}
		if !tc.kept && (got.Soloist.APIKey != "" || got.Account.Token != nil) {
			t.Errorf(
				"%s: secrets left after the change: key %q, token %+v",
				name,
				got.Soloist.APIKey,
				got.Account.Token,
			)
		}
	}
}

func TestNoKeyRefusesToSaveSecrets(t *testing.T) {
	path := filepath.Join(t.TempDir(), SettingsFile)
	for name, s := range map[string]Settings{
		"API key": {Soloist: SoloistSettings{Mode: soloist.ModeLaunch, APIKey: testKey}},
		"token":   {Account: AccountSettings{ClientID: "<client-id>", Token: secretSettings().Account.Token}},
		"private": {PrivateToken: privateToken(time.Now())},
	} {
		if err := s.Save(path, nil); !errors.Is(err, errNoSecretsKey) {
			t.Errorf("%s: err = %v, want errNoSecretsKey", name, err)
		}
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a refused save wrote the file: %v", err)
	}
	plain := Settings{Soloist: SoloistSettings{Mode: soloist.ModeLaunch, Path: "/path/to/soloist"}}
	if err := plain.Save(path, nil); err != nil {
		t.Fatal(err)
	}
	got, _, err := LoadSettings(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got != plain {
		t.Errorf("loaded %+v, want %+v", got, plain)
	}
}
