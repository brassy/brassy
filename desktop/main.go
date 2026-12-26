// Command brassy-desktop is Brassy.app, a macOS app that shows the Brassy web UI in its own window
// and plays through a built-in Slimproto player, which the server lists as "This computer".
//
// The window loads the UI from a proxy on loopback (internal/proxy), which forwards the API and
// the events WebSocket to the server.
package main

import (
	"context"
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/brassy/player/slim"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/brassy/brassy/desktop/internal/config"
	"github.com/brassy/brassy/desktop/internal/connect"
	"github.com/brassy/brassy/desktop/internal/links"
	"github.com/brassy/brassy/desktop/internal/nowplaying"
	"github.com/brassy/brassy/desktop/internal/proxy"
	"github.com/brassy/brassy/desktop/internal/secrets"
	"github.com/brassy/brassy/desktop/internal/spotify"
	"github.com/brassy/brassy/internal/version"
	"github.com/brassy/brassy/web"
)

const appName = "Brassy"

// soloistDeviceName is the Soloist device name when none is saved.
const soloistDeviceName = "This computer"

// appIcon is the Dock icon when the app runs outside its bundle, which has AppIcon.icns.
// make desktop-icon redraws it from build/icon.svg.
//
//go:embed build/appicon.png
var appIcon []byte

// discoverWait is how long discovery collects replies.
const discoverWait = 3 * time.Second

// firstWait is how long the window waits for the first attempt to connect before it opens.
const firstWait = time.Second

func main() {
	var o config.Overrides
	flag.StringVar(
		&o.Server,
		"server",
		"",
		"Brassy server host[:port] for Slimproto (default: the saved one, or discovery)",
	)
	flag.StringVar(
		&o.HTTP,
		"http",
		"",
		"Brassy server base URL, http(s)://host:port (default: the saved one, or discovery)",
	)
	flag.StringVar(&o.Name, "name", "", "player name (default: the saved one, or the computer name)")
	flag.IntVar(
		&o.Port,
		"port",
		0,
		"loopback port of the UI (default: the saved one, or "+strconv.Itoa(config.DefaultPort)+")",
	)
	debug := flag.Bool("debug", false, "log at debug level")
	flag.Parse()

	level := zerolog.InfoLevel
	if *debug {
		level = zerolog.DebugLevel
	}
	log.Logger = zerolog.New(zerolog.ConsoleWriter{Out: os.Stderr, TimeFormat: "15:04:05.000"}).
		Level(level).With().Timestamp().Logger()

	if err := run(o); err != nil {
		log.Error().Err(err).Msg("brassy-desktop")
		if !errors.As(err, new(appError)) {
			showError(err.Error())
		}
		os.Exit(1)
	}
}

// run starts the app and returns once it quits.
//
//nolint:funlen // wires the components up in order; split up it reads worse
func run(o config.Overrides) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	path, err := config.Path()
	if err != nil {
		return err
	}
	lock, err := config.Lock(path)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()

	cfg, dirty, lns, err := setup(path, o)
	if err != nil {
		return err
	}

	name := cfg.Name
	if name == "" {
		name = defaultName()
	}
	mac := cfg.HardwareAddr()
	playerID := "slimproto:" + mac.String()

	ui := web.Assets()
	if ui == nil {
		log.Warn().Msg("built without the web UI; build with make desktop")
	}
	var (
		px      *proxy.Proxy
		players sync.WaitGroup
	)
	conn := connect.New(ctx, path, cfg, dirty, func(ctx context.Context, to netip.Addr) ([]slim.Server, error) {
		return slim.Discover(ctx, to, discoverWait)
	}, func(c config.Config) {
		target, err := config.ParseHTTP(c.HTTP)
		if err != nil { // Resolve gave or checked it
			log.Error().Err(err).Msg("server address")
			return
		}
		px.SetTarget(target)
		client := slim.New(slim.Config{Server: c.Server, Name: name, MAC: mac})
		players.Go(func() { client.Run(ctx) })
		log.Info().Str("server", c.HTTP).Str("player", playerID).Int("port", c.Port).Msg("connected")
	}, func() {
		px.ServeUI()
		log.Info().Msg("Spotify only, until a server is connected")
	})
	sp, err := newSpotify(ctx, path, cfg.Port)
	if err != nil {
		return err
	}
	defer sp.Stop()
	// The Spotify routes answer whether or not Brassy is connected.
	desktop := http.NewServeMux()
	desktop.Handle("/desktop/spotify/", sp)
	nowPlaying := nowplaying.New(nowplaying.System, "http://127.0.0.1:"+strconv.Itoa(cfg.Port))
	desktop.Handle("/desktop/nowplaying", nowPlaying)
	desktop.Handle("POST /desktop/open", links.Handler(func(url string) error {
		return application.Get().Browser.OpenURL(url)
	}))
	desktop.Handle("/", conn)
	px = proxy.New(
		ui,
		proxy.Meta{PlayerID: playerID, Version: version.Version + " (" + version.ShortCommit() + ")"},
		cfg.Port,
		desktop,
	)

	srv := &http.Server{Handler: px, ReadHeaderTimeout: 10 * time.Second}
	for _, ln := range lns {
		go func() {
			if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
				log.Error().Err(err).Msg("proxy stopped")
			}
		}()
	}

	// A saved server that answers is found at once: wait a moment for it, so that the window opens
	// on the UI rather than on the connect page for a split second.
	first := make(chan struct{})
	go func() {
		defer close(first)
		_ = conn.Connect(connect.Request{})
	}()
	select {
	case <-first:
	case <-time.After(firstWait):
	}

	app := application.New(application.Options{
		Name: appName,
		Icon: appIcon,
		Mac:  application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
		OnShutdown: func() {
			cancel()
			nowPlaying.Close()
			// Before the server: a launched Soloist is stopped, and waited for, here.
			sp.Stop()
			sctx, scancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer scancel()
			_ = srv.Shutdown(sctx)
			done := make(chan struct{})
			go func() { players.Wait(); close(done) }()
			select {
			case <-done:
			case <-sctx.Done():
			}
		},
	})
	setMenu(app)
	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:  appName,
		Width:  1280,
		Height: 800,
		URL:    "http://localhost:" + strconv.Itoa(cfg.Port) + "/",
	})
	if err := app.Run(); err != nil {
		return appError{err}
	}
	return nil
}

func setMenu(app *application.App) {
	menu := app.NewMenu()
	menu.AddRole(application.AppMenu)  // includes Quit
	menu.AddRole(application.EditMenu) // copy and paste in the WebView need it
	menu.AddRole(application.WindowMenu)
	app.Menu.Set(menu)
}

// appError is an error of the running app, rather than one that stopped it from starting.
type appError struct{ error }

// listen opens the proxy's port on both loopback addresses, since the window loads localhost,
// which may resolve to either. IPv6 loopback is skipped only when the system has none.
func listen(port int) ([]net.Listener, error) {
	var lns []net.Listener
	for _, host := range []string{"127.0.0.1", "::1"} {
		ln, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
		if errors.Is(err, syscall.EADDRINUSE) {
			for _, l := range lns {
				_ = l.Close()
			}
			return nil, fmt.Errorf("port %d is in use; pass -port to use another", port)
		}
		if host == "::1" && (errors.Is(err, syscall.EADDRNOTAVAIL) || errors.Is(err, syscall.EAFNOSUPPORT)) {
			log.Debug().Err(err).Msg("no IPv6 loopback")
			continue
		}
		if err != nil {
			for _, l := range lns {
				_ = l.Close()
			}
			return nil, err
		}
		lns = append(lns, ln)
	}
	return lns, nil
}

// setup loads the saved config, applies the flags and opens the proxy's port. It doesn't save:
// dirty reports whether the config differs from the saved one, and the connector saves it once a
// server is found, so that a value the app couldn't use, such as a -port that is taken or a
// -server that doesn't answer, isn't kept for the next launch.
func setup(path string, o config.Overrides) (cfg config.Config, dirty bool, lns []net.Listener, err error) {
	cfg, loaded, err := config.Load(path)
	if err != nil {
		return config.Config{}, false, nil, err
	}
	applied, err := cfg.Apply(o)
	if err != nil {
		return config.Config{}, false, nil, err
	}
	lns, err = listen(cfg.Port)
	if err != nil {
		return config.Config{}, false, nil, err
	}
	return cfg, loaded || applied, lns, nil
}

// showError shows msg in a window of its own and exits with status 1 once it is closed. A
// window, unlike a dialog with no window behind it, can't open unseen behind other apps.
func showError(msg string) {
	app := application.New(application.Options{
		Name:         appName,
		Icon:         appIcon,
		Mac:          application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
		PostShutdown: func() { os.Exit(1) },
	})
	setMenu(app)
	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:  appName,
		Width:  560,
		Height: 360,
		HTML:   connect.ErrorPage(msg),
	})
	_ = app.Run()
}

// newSpotify starts the Spotify service on the settings beside the config at path. A launched
// Soloist keeps its data in the config dir and its cache in the user's cache dir. port is the
// proxy's, where Spotify sends the browser back after signing in.
func newSpotify(ctx context.Context, path string, port int) (*spotify.Service, error) {
	opts := spotify.Options{
		SettingsPath:      spotify.SettingsPath(path),
		DataDir:           filepath.Join(filepath.Dir(path), "soloist"),
		DefaultDeviceName: soloistDeviceName,
		Port:              port,
	}
	key, err := secrets.MachineKey(ctx)
	if err != nil {
		log.Error().
			Err(err).
			Msg("spotify: no key to seal secrets with; the API key and sign-in can't be loaded or saved")
	}
	opts.SecretsKey = key
	if dir, err := os.UserCacheDir(); err == nil {
		opts.CacheDir = filepath.Join(dir, "Brassy", "soloist")
	}
	return spotify.New(ctx, opts)
}

// defaultName is the computer's name, as the player name.
func defaultName() string {
	h, err := os.Hostname()
	if err != nil || h == "" {
		return appName
	}
	return strings.TrimSuffix(h, ".local")
}
