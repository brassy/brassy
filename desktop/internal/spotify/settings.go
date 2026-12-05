// Package spotify holds the desktop app's Spotify settings and serves its /desktop/spotify/ routes,
// which run or connect to Spotify Soloist (internal/soloist), sign in to a Spotify account, and
// show and control the account's playback through the Web API.
package spotify

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/oauth2"

	"github.com/tallica/music-server/desktop/internal/config"
	"github.com/tallica/music-server/desktop/internal/soloist"
)

// SettingsFile is the settings' file name, beside the app's config.json.
const SettingsFile = "spotify.json"

// Settings is what spotify.json holds. It has secrets, so it is written readable by the user only
// and never sent to the page as it is.
type Settings struct {
	Soloist SoloistSettings `json:"soloist"`
	Account AccountSettings `json:"account"`
}

// AccountSettings is the Spotify account the remote uses: the client ID of the user's own Spotify
// developer app, and the token from signing in with it. No token means not connected.
type AccountSettings struct {
	ClientID string        `json:"clientId,omitempty"`
	Token    *oauth2.Token `json:"token,omitempty"`
}

// SoloistSettings says how the app reaches Soloist. Launch uses Path, APIKey, DeviceName and
// Volume; connect uses Addr. An empty DeviceName means the computer's name.
type SoloistSettings struct {
	Mode       soloist.Mode `json:"mode"`
	Path       string       `json:"path,omitempty"`
	APIKey     string       `json:"apiKey,omitempty"`
	DeviceName string       `json:"deviceName,omitempty"`
	Addr       string       `json:"addr,omitempty"`
	// Volume is the last volume a launched Soloist reported, from 0 to 100, which the next one
	// starts at; nil before any.
	Volume *int `json:"volume,omitempty"`
}

// SettingsPath returns where the settings are saved, beside the app's config at configPath.
func SettingsPath(configPath string) string {
	return filepath.Join(filepath.Dir(configPath), SettingsFile)
}

// LoadSettings reads the settings at path. A missing file gives the defaults, with Soloist off.
func LoadSettings(path string) (Settings, error) {
	s := Settings{Soloist: SoloistSettings{Mode: soloist.ModeOff}}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return Settings{}, err
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return Settings{}, fmt.Errorf("%s: %w", path, err)
	}
	if s.Soloist.Mode == "" {
		s.Soloist.Mode = soloist.ModeOff
	}
	if err := s.Soloist.validate(); err != nil {
		return Settings{}, fmt.Errorf("%s: %w", path, err)
	}
	// A volume out of range is dropped rather than refused: it only sets where Soloist starts.
	if v := s.Soloist.Volume; v != nil && (*v < 0 || *v > 100) {
		s.Soloist.Volume = nil
	}
	// A token is only good with the client ID it was issued to.
	if s.Account.ClientID == "" {
		s.Account.Token = nil
	}
	return s, nil
}

// Save writes the settings to path, readable by the user only.
func (s Settings) Save(path string) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return config.WriteFile(path, append(b, '\n'))
}

// validate checks the mode, and the address when connecting. A launch with a missing binary or
// key is saved: the runner's status says what is missing.
func (s SoloistSettings) validate() error {
	switch s.Mode {
	case soloist.ModeOff, soloist.ModeLaunch:
		return nil
	case soloist.ModeConnect:
		return checkAddr(s.Addr)
	default:
		return fmt.Errorf("unknown Soloist mode %q", s.Mode)
	}
}

// checkAddr checks that addr is host:port, as Soloist's --ws takes it.
func checkAddr(addr string) error {
	if addr == "" {
		return errors.New("no Soloist address set")
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil || host == "" {
		return fmt.Errorf("the Soloist address %q isn't host:port", addr)
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("the Soloist address %q has no valid port", addr)
	}
	return nil
}

func (s SoloistSettings) trim() SoloistSettings {
	s.Path = strings.TrimSpace(s.Path)
	s.APIKey = strings.TrimSpace(s.APIKey)
	s.DeviceName = strings.TrimSpace(s.DeviceName)
	s.Addr = strings.TrimSpace(s.Addr)
	return s
}
