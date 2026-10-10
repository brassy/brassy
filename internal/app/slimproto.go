package app

import (
	"context"
	"net/netip"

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
		Version: version.Version, Seek: flacSeeker(env.lib),
		// A player built into a streamer is named after the streamer's UPnP renderer.
		NameFor: func(addr netip.Addr) string {
			for _, d := range env.reg.List() {
				if d.Online && d.Driver == "upnp" && d.Address == addr.String() {
					return d.Name
				}
			}
			return ""
		},
	})
	return s.Run(ctx)
}
