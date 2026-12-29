package main

import (
	"strings"

	"github.com/rs/zerolog/log"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/brassy/brassy/desktop/internal/about"
	"github.com/brassy/brassy/desktop/internal/nowplaying"
	"github.com/brassy/brassy/internal/version"
)

const repoURL = "https://github.com/brassy/brassy"

// pages are the Go menu's items, by the UI's route names; "" is a separator.
var pages = []struct{ label, route, key string }{
	{"Home", "home", "CmdOrCtrl+1"},
	{"Albums", "albums", "CmdOrCtrl+2"},
	{"Artists", "artists", "CmdOrCtrl+3"},
	{"Playlists", "playlists", "CmdOrCtrl+4"},
	{"Favourites", "favourites", "CmdOrCtrl+5"},
	{},
	{"Queue", "queue", "CmdOrCtrl+6"},
	{"Now Playing", "now-playing", "CmdOrCtrl+7"},
	{"Devices", "devices", "CmdOrCtrl+8"},
}

// setMenu sets the menu bar. command passes a command to the page; it is nil in the error window,
// which has no page and gets no items that need one.
func setMenu(app *application.App, command func(nowplaying.Command) bool) {
	send := func(c nowplaying.Command) func(*application.Context) {
		return func(*application.Context) {
			if !command(c) {
				log.Debug().Str("cmd", c.Cmd).Msg("menu: no page to take the command")
			}
		}
	}
	open := func(route string) func(*application.Context) {
		return send(nowplaying.Command{Cmd: nowplaying.CmdOpen, Page: route})
	}

	menu := app.NewMenu()
	own := menu.AddSubmenu(appName)
	own.Add("About " + appName).OnClick(func(*application.Context) { about.Show(aboutInfo()) })
	own.AddSeparator()
	if command != nil {
		own.Add("Settings…").SetAccelerator("CmdOrCtrl+,").OnClick(open("settings"))
		own.AddSeparator()
	}
	own.AddRole(application.ServicesMenu)
	own.AddSeparator()
	own.AddRole(application.Hide)
	own.AddRole(application.HideOthers)
	own.AddRole(application.UnHide)
	own.AddSeparator()
	own.AddRole(application.Quit)

	menu.AddRole(application.EditMenu) // copy and paste in the WebView need it

	if command != nil {
		goTo := menu.AddSubmenu("Go")
		for _, p := range pages {
			if p.route == "" {
				goTo.AddSeparator()
				continue
			}
			goTo.Add(p.label).SetAccelerator(p.key).OnClick(open(p.route))
		}
		// No shortcuts: Space and the arrows work in the page, and here they would break typing.
		playback := menu.AddSubmenu("Playback")
		playback.Add("Play/Pause").OnClick(send(nowplaying.Command{Cmd: nowplaying.CmdToggle}))
		playback.Add("Next Track").OnClick(send(nowplaying.Command{Cmd: nowplaying.CmdNext}))
		playback.Add("Previous Track").OnClick(send(nowplaying.Command{Cmd: nowplaying.CmdPrevious}))
	}

	menu.AddRole(application.WindowMenu)

	help := menu.AddSubmenu("Help")
	for _, l := range []struct{ label, url string }{
		{"User Guide", repoURL + "/blob/master/docs/USER_GUIDE.md"},
		{"Troubleshooting", repoURL + "/blob/master/docs/TROUBLESHOOTING.md"},
		{"Report an Issue…", repoURL + "/issues"},
	} {
		help.Add(l.label).OnClick(func(*application.Context) {
			if err := app.Browser.OpenURL(l.url); err != nil {
				log.Error().Err(err).Msg("menu: open link")
			}
		})
	}
	app.Menu.Set(menu)
}

func aboutInfo() about.Info {
	return about.Info{
		Name:      appName,
		Version:   strings.TrimPrefix(version.Version, "v"),
		Build:     version.ShortCommit(),
		Summary:   "Music player for the Brassy server",
		Link:      repoURL,
		Copyright: "Copyright © 2026 Michał Lipski",
		Icon:      appIcon,
	}
}
