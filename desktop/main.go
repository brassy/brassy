// Command musicd-desktop is a macOS app that shows the musicd web UI in its own window and plays
// through a built-in Slimproto player, which musicd lists as "This computer".
//
// The window loads the UI from a proxy on loopback (internal/proxy), which forwards the API and
// the events WebSocket to musicd.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/tallica/music-client/slim"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/tallica/music-server/desktop/internal/config"
	"github.com/tallica/music-server/desktop/internal/proxy"
	"github.com/tallica/music-server/web"
)

const appName = "musicd"

// discoverWait is how long discovery collects replies.
const discoverWait = 3 * time.Second

func main() {
	var o config.Overrides
	flag.StringVar(&o.Server, "server", "", "musicd host[:port] for Slimproto (default: the saved one, or discovery)")
	flag.StringVar(&o.HTTP, "http", "", "musicd base URL, http(s)://host:port (default: the saved one, or discovery)")
	flag.StringVar(&o.Name, "name", "", "player name (default: the saved one, or the computer name)")
	flag.IntVar(&o.Port, "port", 0, "loopback port of the UI (default: the saved one, or "+strconv.Itoa(config.DefaultPort)+")")
	debug := flag.Bool("debug", false, "log at debug level")
	flag.Parse()

	level := zerolog.InfoLevel
	if *debug {
		level = zerolog.DebugLevel
	}
	log.Logger = zerolog.New(zerolog.ConsoleWriter{Out: os.Stderr, TimeFormat: "15:04:05.000"}).
		Level(level).With().Timestamp().Logger()

	if err := run(o); err != nil {
		log.Error().Err(err).Msg("musicd-desktop")
		if !errors.As(err, new(appError)) {
			showError(err.Error())
		}
		os.Exit(1)
	}
}

// run starts the app and returns once it quits.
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

	cfg, lns, err := setup(ctx, path, o, func(ctx context.Context, to netip.Addr) ([]slim.Server, error) {
		return slim.Discover(ctx, to, discoverWait)
	})
	if err != nil {
		return err
	}
	target, err := config.ParseHTTP(cfg.HTTP)
	if err != nil {
		return err
	}

	name := cfg.Name
	if name == "" {
		name = defaultName()
	}
	client := slim.New(slim.Config{Server: cfg.Server, Name: name, MAC: cfg.HardwareAddr()})
	playerID := "slimproto:" + client.MAC()
	clientDone := make(chan struct{})
	go func() {
		defer close(clientDone)
		client.Run(ctx)
	}()

	ui := web.Assets()
	if ui == nil {
		log.Warn().Msg("built without the web UI; build with make desktop")
	}
	srv := &http.Server{
		Handler:           proxy.New(target, ui, playerID, cfg.Port),
		ReadHeaderTimeout: 10 * time.Second,
	}
	for _, ln := range lns {
		go func() {
			if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
				log.Error().Err(err).Msg("proxy stopped")
			}
		}()
	}
	log.Info().Str("musicd", cfg.HTTP).Str("player", playerID).Int("port", cfg.Port).Msg("started")

	app := application.New(application.Options{
		Name: appName,
		Mac:  application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
		OnShutdown: func() {
			cancel()
			sctx, scancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer scancel()
			_ = srv.Shutdown(sctx)
			select {
			case <-clientDone:
			case <-sctx.Done():
			}
		},
	})
	menu := app.NewMenu()
	menu.AddRole(application.AppMenu)  // includes Quit
	menu.AddRole(application.EditMenu) // copy and paste in the WebView need it
	menu.AddRole(application.WindowMenu)
	app.Menu.Set(menu)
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

// setup loads the saved config, applies the flags, finds the server when none is known and opens
// the proxy's port. Only then does it save the config, so that a value the app couldn't use, such
// as a -port that is taken, isn't kept for the next launch.
func setup(ctx context.Context, path string, o config.Overrides, discover config.Discover) (config.Config, []net.Listener, error) {
	cfg, loaded, err := config.Load(path)
	if err != nil {
		return config.Config{}, nil, err
	}
	applied, err := cfg.Apply(o)
	if err != nil {
		return config.Config{}, nil, err
	}
	resolved, err := cfg.Resolve(ctx, discover)
	if errors.Is(err, config.ErrNoServer) {
		return config.Config{}, nil, fmt.Errorf("%w. Start musicd, or pass -server or -http", err)
	}
	if err != nil {
		return config.Config{}, nil, err
	}
	lns, err := listen(cfg.Port)
	if err != nil {
		return config.Config{}, nil, err
	}
	if loaded || applied || resolved {
		if err := cfg.Save(path); err != nil {
			for _, ln := range lns {
				_ = ln.Close()
			}
			return config.Config{}, nil, err
		}
	}
	return cfg, lns, nil
}

// showError shows msg in a dialog and exits with status 1 once it is dismissed.
func showError(msg string) {
	app := application.New(application.Options{Name: appName, PostShutdown: func() { os.Exit(1) }})
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		d := app.Dialog.Error().SetTitle(appName).SetMessage(msg)
		d.AddButton("Quit").SetAsDefault().OnClick(app.Quit)
		d.Show()
	})
	_ = app.Run()
}

// defaultName is the computer's name, as the player name.
func defaultName() string {
	h, err := os.Hostname()
	if err != nil || h == "" {
		return appName
	}
	return strings.TrimSuffix(h, ".local")
}
