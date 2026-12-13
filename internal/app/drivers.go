package app

import (
	"context"
	"net/netip"

	"github.com/brassy/brassy/internal/netutil"
	"github.com/brassy/brassy/internal/player/upnp"
)

func init() {
	drivers = append(drivers, runUPnP)
}

// runUPnP starts the UPnP control point when enabled.
func runUPnP(ctx context.Context, env driverEnv) error {
	if !env.cfg.UPnP.Enabled {
		return nil
	}
	if !env.advertise.IsValid() {
		env.log.Warn().Msg("UPnP control point disabled: no address to advertise to renderers")
		return nil
	}
	d := upnp.NewDriver(upnp.Options{
		Log:            env.log,
		Registry:       env.reg,
		Mux:            env.mux,
		LANOnly:        env.cfg.LANOnly,
		SearchInterval: env.cfg.UPnP.SearchEvery,
		Static:         env.cfg.UPnP.Renderers,
		CallbackBase: func(remote netip.Addr) string {
			addr := env.advertise
			if env.cfg.AdvertiseAddress == "" {
				addr = netutil.AddressFor(remote, env.advertise)
			}
			return "http://" + netip.AddrPortFrom(addr, uint16(env.port)).String()
		},
	})
	return d.Run(ctx)
}
