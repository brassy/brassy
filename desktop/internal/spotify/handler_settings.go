package spotify

import (
	"fmt"
	"net/http"
	"strings"
	"unicode"

	"github.com/rs/zerolog/log"

	"github.com/brassy/brassy/desktop/internal/soloist"
)

// settingsView is GET /desktop/spotify/settings. It says whether a key is saved, never the key.
type settingsView struct {
	Soloist     soloistView `json:"soloist"`
	Account     accountView `json:"account"`
	PrivateHome bool        `json:"privateHome"`
}

type accountView struct {
	ClientID string `json:"clientId"`
}

type soloistView struct {
	Mode       soloist.Mode `json:"mode"`
	Path       string       `json:"path"`
	HasAPIKey  bool         `json:"hasApiKey"`
	DeviceName string       `json:"deviceName"`
	Addr       string       `json:"addr"`
	// LaunchSupported is false on an Intel Mac, which has no Soloist build.
	LaunchSupported bool `json:"launchSupported"`
}

func (s *Service) viewLocked() settingsView {
	so := s.settings.Soloist
	return settingsView{Soloist: soloistView{
		Mode:            so.Mode,
		Path:            so.Path,
		HasAPIKey:       so.APIKey != "",
		DeviceName:      s.deviceName(),
		Addr:            so.Addr,
		LaunchSupported: s.goarch == "arm64",
	}, Account: accountView{ClientID: s.settings.Account.ClientID}, PrivateHome: s.settings.PrivateHome}
}

func (s *Service) serveSettings(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	v := s.viewLocked()
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, v)
}

// settingsUpdate is the body of PUT /desktop/spotify/settings: the GET shape, plus apiKey when it
// changes. An apiKey left out keeps the saved key; an empty one removes it. A section or
// privateHome left out keeps what is saved.
type settingsUpdate struct {
	Soloist     *soloistUpdate `json:"soloist"`
	Account     *accountView   `json:"account"`
	PrivateHome *bool          `json:"privateHome"`
}

type soloistUpdate struct {
	Mode       soloist.Mode `json:"mode"`
	Path       string       `json:"path"`
	APIKey     *string      `json:"apiKey"`
	DeviceName string       `json:"deviceName"`
	Addr       string       `json:"addr"`
}

func (s *Service) saveSettings(w http.ResponseWriter, r *http.Request) {
	var req settingsUpdate
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Soloist == nil && req.Account == nil && req.PrivateHome == nil {
		http.Error(w, "nothing to save", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.settings
	if req.Soloist != nil {
		var err error
		if next.Soloist, err = s.soloistSettings(*req.Soloist); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if next.Soloist.APIKey != s.settings.Soloist.APIKey {
			next.secretsChanged()
		}
	}
	accountChanged := false
	if req.Account != nil {
		// A token is only good with the client ID it was issued to.
		if id := strings.TrimSpace(req.Account.ClientID); id != next.Account.ClientID {
			next.Account = AccountSettings{ClientID: id}
			next.secretsChanged()
			accountChanged = true
		}
	}
	if req.PrivateHome != nil {
		next.PrivateHome = *req.PrivateHome
	}
	if err := next.Save(s.opts.SettingsPath, s.opts.SecretsKey); err != nil {
		log.Error().Err(err).Msg("spotify: save settings")
		http.Error(w, "couldn't save the settings", http.StatusInternalServerError)
		return
	}
	s.settings = next
	if accountChanged {
		s.accountGen++
		log.Info().Bool("clientId", next.Account.ClientID != "").Msg("spotify: client ID saved")
	}
	if req.Soloist != nil {
		// Restarting even when nothing changed lets a Soloist build replaced at the same path,
		// after the old one expired, start without other changes.
		s.restartLocked()
		log.Info().Str("mode", string(next.Soloist.Mode)).Msg("spotify: Soloist settings saved")
	}
	writeJSON(w, http.StatusOK, s.viewLocked())
}

// maxAPIKeyLen is the longest key Soloist's setup-api-key reads.
const maxAPIKeyLen = 4096

// soloistSettings makes the Soloist settings from an update. The default device name is kept
// unsaved, so it follows the default.
func (s *Service) soloistSettings(req soloistUpdate) (SoloistSettings, error) {
	next := SoloistSettings{
		Mode:       req.Mode,
		Path:       req.Path,
		APIKey:     s.settings.Soloist.APIKey,
		Volume:     s.settings.Soloist.Volume,
		DeviceName: req.DeviceName,
		Addr:       req.Addr,
	}
	if req.APIKey != nil {
		next.APIKey = strings.TrimSpace(*req.APIKey)
		// Soloist's setup-api-key takes one line without spaces.
		if len(next.APIKey) > maxAPIKeyLen || strings.ContainsFunc(next.APIKey, unicode.IsSpace) {
			return next, fmt.Errorf("the Soloist API key must have no spaces and at most %d characters", maxAPIKeyLen)
		}
	}
	next = next.trim()
	if next.DeviceName == s.opts.DefaultDeviceName {
		next.DeviceName = ""
	}
	return next, next.validate()
}
