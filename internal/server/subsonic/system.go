package subsonic

import (
	"errors"
	"strings"

	"github.com/tallica/music-server/internal/scanner"
)

func (a *API) ping(*call) (*response, error) { return ok(), nil }

func (a *API) getLicense(*call) (*response, error) {
	r := ok()
	r.License = &license{Valid: true}
	return r, nil
}

func (a *API) getOpenSubsonicExtensions(*call) (*response, error) {
	r := ok()
	r.OpenSubsonicExtensions = &[]extension{
		{Name: "apiKeyAuthentication", Versions: []int{1}},
		{Name: "formPost", Versions: []int{1}},
	}
	return r, nil
}

// owner is the name shown as the owner of playlists and as the logged-in user. Playlists are
// shared by all users, so each app sees them as its own and lets its user edit them.
func (c *call) owner() string {
	if c.user != nil {
		return c.user.Username
	}
	if name := c.api.Config.Username; name != "" {
		return name
	}
	return "musicd"
}

func (a *API) getUser(c *call) (*response, error) {
	name := c.str("username")
	if name != "" && !strings.EqualFold(name, c.owner()) { // usernames are not secret
		return nil, errNotFound("user")
	}
	roots, err := a.Scanner.Roots(c.ctx)
	if err != nil {
		return nil, err
	}
	folders := []int64{}
	for _, r := range roots {
		if r.Enabled {
			folders = append(folders, r.ID)
		}
	}
	r := ok()
	r.User = &user{
		Username: c.owner(), ScrobblingEnabled: true, AdminRole: c.admin(), SettingsRole: c.admin(), DownloadRole: true,
		PlaylistRole: true, CoverArtRole: true, StreamRole: true, Folders: folders,
	}
	return r, nil
}

func (a *API) scanStatus(c *call) (*response, error) {
	st := a.Scanner.Status()
	out := &scanStatus{Scanning: st.Running, Count: int64(st.Scanned)}
	if !st.Running {
		stats, err := a.Library.Stats(c.ctx)
		if err != nil {
			return nil, err
		}
		out.Count = int64(stats.Tracks)
	}
	r := ok()
	r.ScanStatus = out
	return r, nil
}

func (a *API) getScanStatus(c *call) (*response, error) { return a.scanStatus(c) }

func (a *API) startScan(c *call) (*response, error) {
	if !c.admin() {
		return nil, &apiError{Code: codeNotAuthorized, Message: "Starting a scan needs the admin role"}
	}
	full := c.bool("fullScan")
	if !a.Scanner.Status().Running {
		go func() {
			// Detached from the request: the scan outlives it.
			if err := a.Scanner.TryScanAll(a.Context, full); err != nil && !errors.Is(err, scanner.ErrBusy) {
				a.Log.Warn().Err(err).Msg("scan")
			}
		}()
	}
	r := ok()
	r.ScanStatus = &scanStatus{Scanning: true}
	return r, nil
}
