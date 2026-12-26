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

	"github.com/rs/zerolog/log"
	"golang.org/x/oauth2"

	"github.com/brassy/brassy/desktop/internal/config"
	"github.com/brassy/brassy/desktop/internal/secrets"
	"github.com/brassy/brassy/desktop/internal/soloist"
)

// SettingsFile is the settings' file name, beside the app's config.json.
const SettingsFile = "spotify.json"

// sealedAD is the additional data the secrets box is sealed with.
const sealedAD = "brassy-desktop spotify.json v1"

// errNoSecretsKey is a save of settings with secrets when there is no key to seal them with.
var errNoSecretsKey = errors.New("no key to seal the Spotify secrets with")

// Settings is what spotify.json holds. Its secrets, the Soloist API key and the tokens of the two
// sign-ins, are sealed in the file (fileSettings); the rest is plain JSON. It is written readable
// by the user only and never sent to the page as it is.
type Settings struct {
	Soloist SoloistSettings `json:"soloist"`
	Account AccountSettings `json:"account"`
	// PrivateHome lets the app ask Spotify's private API for "Made for you" (private.go).
	PrivateHome bool `json:"privateHome,omitempty"`
	// PrivateToken is from the sign-in to that API (private_auth.go), apart from Account. It is
	// only ever written sealed.
	PrivateToken *oauth2.Token `json:"-"`
	// unopened is a sealed box in the file that couldn't be opened, with no key or the key of
	// another Mac. Save keeps it, so a start that can't read the hardware UUID doesn't lose the
	// secrets for good, until a save that changes a secret drops it (secretsChanged).
	unopened *secrets.Box
}

// AccountSettings is the Spotify account the remote uses: the client ID of the user's own Spotify
// developer app, and the token from signing in with it. No token means not connected.
type AccountSettings struct {
	ClientID string        `json:"clientId,omitempty"`
	Token    *oauth2.Token `json:"token,omitempty"`
	// Scopes is the space-separated grant of the sign-in that made Token, since a saved token
	// doesn't keep it. It is no secret. Empty for a sign-in made before it was saved.
	Scopes string `json:"scopes,omitempty"`
}

// SoloistSettings says how the app reaches Soloist. Launch uses Path, APIKey, DeviceName and
// Volume; connect uses Addr. An empty DeviceName means the default name.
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

// fileSettings is spotify.json on disk: the settings without their secrets, which are in Sealed.
// A file written before sealing has the secrets in Settings and no Sealed.
type fileSettings struct {
	Settings
	Sealed *secrets.Box `json:"sealed,omitempty"`
}

// sealedSecrets is the plaintext of fileSettings.Sealed.
type sealedSecrets struct {
	APIKey       string        `json:"apiKey,omitempty"`
	Token        *oauth2.Token `json:"token,omitempty"`
	PrivateToken *oauth2.Token `json:"privateToken,omitempty"`
}

// SettingsPath returns where the settings are saved, beside the app's config at configPath.
func SettingsPath(configPath string) string {
	return filepath.Join(filepath.Dir(configPath), SettingsFile)
}

// LoadSettings reads the settings at path, opening their secrets with key. A missing file gives
// the defaults, with Soloist off. Secrets that can't be opened, with no key or on another Mac,
// load as empty: no API key and no sign-in. migrate reports a file that has secrets in plain
// text, which the caller saves again to seal them.
func LoadSettings(path string, key []byte) (s Settings, migrate bool, err error) {
	f := fileSettings{Soloist: SoloistSettings{Mode: soloist.ModeOff}}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return f.Settings, false, nil
	}
	if err != nil {
		return Settings{}, false, err
	}
	if err := json.Unmarshal(b, &f); err != nil {
		return Settings{}, false, fmt.Errorf("%s: %w", path, err)
	}
	s = f.Settings
	migrate = s.Soloist.APIKey != "" || s.Account.Token != nil
	if f.Sealed != nil {
		// Sealed secrets win over any left in plain text, which the migration removes.
		s.Soloist.APIKey, s.Account.Token = "", nil
		sec, err := openSecrets(key, f.Sealed)
		if err != nil {
			log.Warn().Err(err).Msg("spotify: the saved API key and sign-ins can't be read on this Mac")
			s.unopened = f.Sealed
		} else {
			s.Soloist.APIKey, s.Account.Token, s.PrivateToken = sec.APIKey, sec.Token, sec.PrivateToken
		}
	}
	if s.Soloist.Mode == "" {
		s.Soloist.Mode = soloist.ModeOff
	}
	if err := s.Soloist.validate(); err != nil {
		return Settings{}, false, fmt.Errorf("%s: %w", path, err)
	}
	// A volume out of range is dropped rather than refused: it only sets where Soloist starts.
	if v := s.Soloist.Volume; v != nil && (*v < 0 || *v > 100) {
		s.Soloist.Volume = nil
	}
	// A token is only good with the client ID it was issued to.
	if s.Account.ClientID == "" {
		s.Account.Token, s.Account.Scopes = nil, ""
	}
	return s, migrate, nil
}

func openSecrets(key []byte, b *secrets.Box) (sealedSecrets, error) {
	var sec sealedSecrets
	if key == nil {
		return sec, errNoSecretsKey
	}
	plain, err := secrets.Open(key, b, []byte(sealedAD))
	if err != nil {
		return sec, err
	}
	if err := json.Unmarshal(plain, &sec); err != nil {
		return sealedSecrets{}, err
	}
	return sec, nil
}

// Save writes the settings to path, readable by the user only, with their secrets sealed with
// key. Settings with secrets and no key fail with errNoSecretsKey; they are never written in plain
// text. A box that couldn't be opened is written back as it is, unless the secrets changed.
func (s Settings) Save(path string, key []byte) error {
	f := fileSettings{Settings: s, Sealed: s.unopened}
	sec := sealedSecrets{APIKey: s.Soloist.APIKey, Token: s.Account.Token, PrivateToken: s.PrivateToken}
	f.Soloist.APIKey, f.Account.Token = "", nil
	if sec != (sealedSecrets{}) {
		if key == nil {
			return errNoSecretsKey
		}
		plain, err := json.Marshal(sec)
		if err != nil {
			return err
		}
		if f.Sealed, err = secrets.Seal(key, plain, []byte(sealedAD)); err != nil {
			return err
		}
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	return config.WriteFile(path, append(b, '\n'))
}

// secretsChanged drops a box that couldn't be opened, for a save that changes a secret: the
// user's change replaces the secrets in it, which would otherwise come back on the Mac that can
// open it. A save that leaves the secrets as they are, such as clearing an empty key, keeps it.
func (s *Settings) secretsChanged() {
	s.unopened = nil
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
