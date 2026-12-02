// Package app wires the musicd components together and runs them.
package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/tallica/music-server/internal/artwork"
	"github.com/tallica/music-server/internal/auth"
	"github.com/tallica/music-server/internal/config"
	"github.com/tallica/music-server/internal/events"
	"github.com/tallica/music-server/internal/library"
	"github.com/tallica/music-server/internal/listenbrainz"
	"github.com/tallica/music-server/internal/netutil"
	"github.com/tallica/music-server/internal/playback"
	"github.com/tallica/music-server/internal/scanner"
	"github.com/tallica/music-server/internal/server"
	"github.com/tallica/music-server/internal/server/rest"
	"github.com/tallica/music-server/internal/server/spa"
	"github.com/tallica/music-server/internal/server/subsonic"
	"github.com/tallica/music-server/internal/store"
	"github.com/tallica/music-server/internal/stream"
	"github.com/tallica/music-server/internal/version"
	"github.com/tallica/music-server/web"
)

// Run starts every component and blocks until ctx is cancelled.
func Run(ctx context.Context, cfg *config.Config, log zerolog.Logger) error {
	started := time.Now()
	log.Info().Str("version", version.Version).Str("data_dir", cfg.DataDir).Strs("music_dirs", cfg.MusicDirs).
		Msg("starting musicd")

	db, err := store.Open(ctx, filepath.Join(cfg.DataDir, "musicd.db"))
	if err != nil {
		return err
	}
	defer func() {
		if err := db.Close(); err != nil {
			log.Warn().Err(err).Msg("close database")
		}
	}()

	srv := server.New(cfg.HTTP.Listen, log)
	if err := srv.Listen(); err != nil {
		return err
	}
	port := srv.Port()

	advertise, err := netutil.AdvertiseAddress(cfg.AdvertiseAddress)
	if err != nil {
		log.Warn().Err(err).Msg("no advertise address; network players will not be able to stream")
	} else {
		log.Info().Str("advertise_address", advertise.String()).Int("port", port).Msg("advertising")
	}
	baseURL := func(info playback.PlayerInfo) string {
		if info.Driver == "browser" {
			return "" // same origin
		}
		addr := advertise
		if cfg.AdvertiseAddress == "" && info.Address != "" {
			if remote, err := netip.ParseAddr(info.Address); err == nil {
				addr = netutil.AddressFor(remote, advertise)
			}
		}
		return "http://" + netip.AddrPortFrom(addr, uint16(port)).String()
	}

	bus := events.New()
	art := artwork.New(db, cfg.DataDir, log)
	lib := library.New(db)
	sc := scanner.New(db, art, bus, log, scanner.Options{
		SplitAlbumsByFolder: cfg.Scan.SplitAlbumsByFolder,
		ArtistSeparators:    cfg.Scan.ArtistSeparators,
	})
	if err := sc.SyncRoots(ctx, cfg.MusicDirs); err != nil {
		return err
	}

	reg := playback.NewRegistry(db, bus, log)
	if err := reg.Load(ctx); err != nil {
		return fmt.Errorf("load devices: %w", err)
	}
	pbCtx, stopPlayback := context.WithCancel(context.Background())
	pb := playback.NewService(pbCtx, db, lib, reg, bus, log, baseURL)
	if cfg.Playback.Restore {
		if err := pb.Restore(ctx); err != nil {
			log.Warn().Err(err).Msg("restore sessions")
		}
	}
	defer func() {
		start := time.Now()
		stopPlayback()
		pb.Wait()
		log.Debug().Dur("took", time.Since(start)).Msg("playback stopped")
	}()

	ffmpegPath := cfg.FFmpeg.Path
	if ffmpegPath == "" {
		ffmpegPath, _ = exec.LookPath("ffmpeg")
	}

	api := &rest.API{
		Log: log, Config: cfg, Library: lib, Scanner: sc, Bus: bus, Playback: pb, Context: ctx,
		Version: version.Version,
		System: func() rest.SystemInfo {
			info := rest.SystemInfo{
				Version: version.Version, Commit: version.Commit, StartedAt: started.Unix(),
				UptimeSeconds: int64(time.Since(started).Seconds()), FFmpeg: ffmpegPath,
				ServerName: cfg.ServerName, DataDir: cfg.DataDir,
			}
			if advertise.IsValid() {
				info.AdvertiseAddress = advertise.String() + ":" + strconv.Itoa(port)
			}
			return info
		},
	}
	lb := listenbrainz.New(db, log, listenbrainz.Options{Version: version.Version})
	api.ListenBrainz = lb
	if cfg.Auth.Enabled {
		au, err := setupAuth(ctx, cfg, db, log, advertise, port)
		if err != nil {
			return err
		}
		api.Auth = au
	}
	api.Register(srv.Mux)
	streams := &stream.Handler{Library: lib, Log: log}
	if cfg.Slimproto.Enabled {
		// Slimproto players play on across a restart from what they buffered; how far
		// each stream got lets the driver continue it (see slimproto.continueOrphan).
		streams.OnDone = func(d stream.Delivery) {
			// Streams cut by shutdown end after the server's context is cancelled.
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			err := reg.SaveDelivered(ctx, d.Addr, "slimproto",
				playback.Delivered{TrackID: d.TrackID, End: d.End(), Complete: d.Complete()})
			if err != nil {
				log.Warn().Err(err).Msg("save stream delivery")
			}
		}
	}
	srv.Mux.Handle("GET /stream/{id}", netutil.LANOnly(cfg.LANOnly, streams))
	srv.Mux.Handle("HEAD /stream/{id}", netutil.LANOnly(cfg.LANOnly, streams))
	srv.Mux.Handle("GET /art/{id}", netutil.LANOnly(cfg.LANOnly, art))
	if cfg.Subsonic.Enabled {
		sublog := log.With().Str("component", "subsonic").Logger()
		sub := &subsonic.API{
			Log: sublog, Config: cfg.Subsonic, Library: lib, Scanner: sc,
			Streams: streams, Artwork: art, Bus: bus, Context: ctx, ServerVersion: version.Version,
		}
		if api.Auth != nil {
			sub.Accounts = &subsonic.Accounts{Service: api.Auth.Service, Limiter: api.Auth.Limiter,
				ClientIP: api.Auth.ClientIP, Log: sublog}
			if s := cfg.Subsonic; s.Username != "" || s.Password != "" || s.APIKey != "" {
				sublog.Warn().Msg("auth.enabled is on, so subsonic.username, subsonic.password and subsonic.api_key " +
					"are ignored: apps log in with an account and an app password or API token")
			}
		}
		sub.Register(srv.Mux)
		log.Info().Bool("accounts", sub.Accounts != nil).Msg("OpenSubsonic API enabled at /rest")
	}
	ui := spa.Handler(web.Assets())
	if api.Auth != nil {
		ui = rest.NoFraming(ui)
	}
	srv.Mux.Handle("/", ui)

	var wg sync.WaitGroup
	defer func() {
		start := time.Now()
		wg.Wait()
		log.Debug().Dur("took", time.Since(start)).Msg("drivers and scanner stopped")
	}()
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	if cfg.Scan.OnStart || cfg.Scan.Watch {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if cfg.Scan.OnStart {
				if err := sc.ScanAll(runCtx, false); err != nil && runCtx.Err() == nil {
					log.Warn().Err(err).Msg("initial scan")
				}
			}
			if cfg.Scan.Watch {
				if err := sc.Watch(runCtx, cfg.Scan.Interval, 0); err != nil && runCtx.Err() == nil {
					log.Warn().Err(err).Msg("file watcher stopped")
				}
			}
		}()
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		lb.Run(runCtx)
	}()

	if api.Auth != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			expireSessions(runCtx, api.Auth.Service, log)
		}()
	}

	env := driverEnv{cfg: cfg, log: log, reg: reg, mux: srv.Mux, port: port, advertise: advertise, baseURL: baseURL,
		db: db, lib: lib, art: art, pb: pb}
	for _, d := range drivers {
		wg.Add(1)
		go func(d driver) {
			defer wg.Done()
			if err := d(runCtx, env); err != nil && runCtx.Err() == nil {
				log.Warn().Err(err).Msg("player driver stopped")
			}
		}(d)
	}

	err = srv.Serve(ctx)
	cancel()
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	log.Info().Msg("shutting down")
	return err
}

// driverEnv is what a player driver needs to start.
type driverEnv struct {
	cfg       *config.Config
	log       zerolog.Logger
	reg       *playback.Registry
	mux       *http.ServeMux
	port      int
	advertise netip.Addr
	baseURL   func(playback.PlayerInfo) string
	db        *store.DB
	lib       *library.Service
	art       *artwork.Service
	pb        *playback.Service
}

// driver runs a player driver until ctx is cancelled.
type driver func(ctx context.Context, env driverEnv) error

// drivers are the player drivers and protocol servers started with the server.
var drivers []driver

// setupAuth prepares logins for the API (auth.enabled; see docs/AUTH.md).
func setupAuth(ctx context.Context, cfg *config.Config, db *store.DB, log zerolog.Logger,
	advertise netip.Addr, port int) (*rest.Auth, error) {
	alog := log.With().Str("component", "auth").Logger()
	svc := auth.New(db, auth.WithLogger(alog))
	created, err := svc.LoadKey(ctx, filepath.Join(cfg.DataDir, auth.KeyFile))
	if err != nil {
		return nil, fmt.Errorf("app password key: %w", err)
	}
	if created {
		alog.Info().Str("path", filepath.Join(cfg.DataDir, auth.KeyFile)).
			Msg("created the app password key; back it up together with the database")
	}
	clientIP, err := netutil.NewClientIP(cfg.HTTP.TrustedProxies)
	if err != nil {
		return nil, err
	}
	setupURL := "http://localhost:" + strconv.Itoa(port) + "/"
	if advertise.IsValid() {
		setupURL = "http://" + netip.AddrPortFrom(advertise, uint16(port)).String() + "/"
	}
	au := &rest.Auth{Service: svc, Limiter: auth.NewLoginLimiter(nil), ClientIP: clientIP, Log: alog, SetupURL: setupURL}
	if err := au.LogSetupCodeIfNeeded(ctx); err != nil {
		return nil, err
	}
	alog.Info().Strs("trusted_proxies", cfg.HTTP.TrustedProxies).Msg("logins are on for the web UI, /api/v1 and /rest")
	return au, nil
}

// expireSessions deletes expired login sessions now and once a day.
func expireSessions(ctx context.Context, svc *auth.Service, log zerolog.Logger) {
	t := time.NewTicker(24 * time.Hour)
	defer t.Stop()
	for {
		if n, err := svc.DeleteExpiredSessions(ctx); err != nil && ctx.Err() == nil {
			log.Warn().Err(err).Msg("delete expired sessions")
		} else if n > 0 {
			log.Debug().Int64("count", n).Msg("deleted expired sessions")
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
