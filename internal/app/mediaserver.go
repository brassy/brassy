package app

import (
	"context"

	"github.com/tallica/music-server/internal/server/upnpcd"
	"github.com/tallica/music-server/internal/version"
)

func init() {
	drivers = append(drivers, runMediaServer)
}

// runMediaServer starts the UPnP MediaServer when enabled.
func runMediaServer(ctx context.Context, env driverEnv) error {
	if !env.cfg.UPnP.MediaServer {
		return nil
	}
	if !env.advertise.IsValid() {
		env.log.Warn().Msg("UPnP media server disabled: no address to advertise")
		return nil
	}
	ms, err := upnpcd.New(ctx, upnpcd.Options{
		Log: env.log, DB: env.db, Library: env.lib, Name: env.cfg.ServerName, Version: version.Version,
		Advertise: env.advertise, Port: env.port, LANOnly: env.cfg.LANOnly,
	})
	if err != nil {
		return err
	}
	ms.Register(env.mux)
	return ms.Run(ctx)
}
