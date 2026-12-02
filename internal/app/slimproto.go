package app

import (
	"context"
	"net/http"
	"strconv"

	"github.com/tallica/music-server/internal/netutil"
	"github.com/tallica/music-server/internal/player/slimproto"
	"github.com/tallica/music-server/internal/version"
)

func init() {
	drivers = append(drivers, runSlimproto)
}

// runSlimproto starts the Slimproto server for Squeezebox-protocol players when enabled.
func runSlimproto(ctx context.Context, env driverEnv) error {
	if !env.cfg.Slimproto.Enabled {
		return nil
	}
	if !env.advertise.IsValid() {
		env.log.Warn().Msg("Slimproto server disabled: no address to advertise to players")
		return nil
	}
	s := slimproto.New(slimproto.Options{
		Log: env.log, Registry: env.reg, Name: env.cfg.ServerName, Advertise: env.advertise, HTTPPort: env.port,
		Version: version.Version, LANOnly: env.cfg.LANOnly, Seek: flacSeeker(env.lib), FrameAt: flacFrameAt(env.lib),
		Session: env.pb.Session,
	})
	// A WiiM asks what plays over JSON-RPC on the HTTP port, and its app loads the
	// cover from the path given there.
	env.mux.Handle("/jsonrpc.js", netutil.LANOnly(env.cfg.LANOnly, s.JSONRPC()))
	env.mux.Handle("GET /music/{id}/{file}", netutil.LANOnly(env.cfg.LANOnly, http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			env.art.Serve(w, r, id, slimproto.CoverSize(r.PathValue("file")))
		})))
	return s.Run(ctx)
}
