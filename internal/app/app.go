// Package app wires the musicd components together and runs them.
package app

import (
	"context"

	"github.com/rs/zerolog"

	"github.com/tallica/music-server/internal/config"
	"github.com/tallica/music-server/internal/server"
	"github.com/tallica/music-server/internal/server/spa"
	"github.com/tallica/music-server/internal/version"
	"github.com/tallica/music-server/web"
)

// Run starts every component and blocks until ctx is cancelled.
func Run(ctx context.Context, cfg *config.Config, log zerolog.Logger) error {
	log.Info().Str("version", version.Version).Str("data_dir", cfg.DataDir).Msg("starting musicd")
	srv := server.New(cfg.HTTP.Listen, log)
	srv.Mux.Handle("/", spa.Handler(web.Assets()))
	return srv.Serve(ctx)
}
