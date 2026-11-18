// Command musicd is a self-hosted music server for network players.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/tallica/music-server/internal/app"
	"github.com/tallica/music-server/internal/config"
	"github.com/tallica/music-server/internal/logging"
	"github.com/tallica/music-server/internal/version"
)

// multiFlag collects a repeatable string flag.
type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

func main() {
	if err := run(os.Args[1:], os.Stderr); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		fmt.Fprintln(os.Stderr, "musicd:", err)
		os.Exit(1)
	}
}

func run(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("musicd", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		cfgFile   = fs.String("config", "", "path to config.yaml")
		music     multiFlag
		dataDir   = fs.String("data", "", "data directory (database, artwork cache)")
		listen    = fs.String("listen", "", "HTTP listen address, e.g. :8080")
		advertise = fs.String("advertise", "", "IP address to put in URLs handed to devices (default: auto)")
		name      = fs.String("name", "", "server name shown to devices")
		logLevel  = fs.String("log-level", "", "trace, debug, info, warn or error")
		logFormat = fs.String("log-format", "", "text or json")
		noUPnP    = fs.Bool("no-upnp", false, "disable the UPnP control point and MediaServer")
		noWatch   = fs.Bool("no-watch", false, "disable watching music folders for changes")
		noSlim    = fs.Bool("no-slimproto", false, "disable the Slimproto server for Squeezebox-protocol players")
		showVer   = fs.Bool("version", false, "print the version and exit")
		health    = fs.Bool("healthcheck", false, "check that a running musicd answers on /healthz, then exit 0 or 1")
	)
	fs.Var(&music, "music", "music folder (repeatable)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	// The only positional argument is the "user" subcommand. Flags before it that it also
	// understands (--config, --data) are passed on, so "musicd --config x user list" works.
	if fs.NArg() > 0 {
		if fs.Arg(0) != "user" {
			return fmt.Errorf("unexpected argument %q (the only subcommand is \"user\")", fs.Arg(0))
		}
		var userArgs []string
		if set["config"] {
			userArgs = append(userArgs, "--config", *cfgFile)
		}
		if set["data"] {
			userArgs = append(userArgs, "--data", *dataDir)
		}
		userArgs = append(userArgs, fs.Args()[1:]...)
		return runUser(context.Background(), userArgs, userIO{stdin: os.Stdin, stdout: os.Stdout, stderr: stderr}, os.Environ())
	}
	if *showVer {
		fmt.Fprintf(stderr, "musicd %s (%s, %s)\n", version.Version, version.Commit, version.Date)
		return nil
	}

	overrides := map[string]any{}
	str := func(flagName, key, val string) {
		if set[flagName] {
			overrides[key] = val
		}
	}
	str("data", "data_dir", *dataDir)
	str("listen", "http.listen", *listen)
	str("advertise", "advertise_address", *advertise)
	str("name", "server_name", *name)
	str("log-level", "log.level", *logLevel)
	str("log-format", "log.format", *logFormat)
	if len(music) > 0 {
		overrides["music_dirs"] = []string(music)
	}
	if *noUPnP {
		overrides["upnp.enabled"] = false
		overrides["upnp.mediaserver"] = false
	}
	if *noWatch {
		overrides["scan.watch"] = false
	}
	if *noSlim {
		overrides["slimproto.enabled"] = false
	}

	cfg, err := config.Load(config.Options{File: *cfgFile, Environ: os.Environ(), Overrides: overrides})
	if err != nil {
		return err
	}
	if *health {
		return healthcheck(context.Background(), cfg.HTTP.Listen)
	}
	log := logging.New(cfg.Log.Level, cfg.Log.Format, stderr)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return app.Run(ctx, cfg, log)
}
