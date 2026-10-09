// Command fakerenderer runs a simulated UPnP MediaRenderer for development and
// manual testing without hardware. It does not play audio: it accepts the
// control point's commands, reports a transport state, advances tracks when
// their duration has elapsed and supports gapless handoff.
//
// Point musicd at it with the upnp.renderers setting, for example:
//
//	fakerenderer -listen 127.0.0.1:49200
//	MUSICD_UPNP__RENDERERS=http://127.0.0.1:49200/desc.xml musicd --advertise 127.0.0.1
package main

import (
	"flag"
	"fmt"
	"os"
	"os/signal"

	"github.com/tallica/music-server/internal/player/upnp/upnptest"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:49200", "listen address")
	name := flag.String("name", "Fake Renderer", "friendly name")
	noGapless := flag.Bool("no-gapless", false, "do not offer SetNextAVTransportURI")
	lag := flag.Duration("lag", 0, "delay before commands take effect, like slow real renderers (e.g. 700ms)")
	wiim := flag.Bool("wiim", false, "mimic quirks seen on a WiiM Pro Plus: a placeholder track URI, "+
		"the full duration as the position while stopped, STOPPED while seeking, the previous "+
		"track's position for a moment after switching tracks, and playing after a seek while paused")
	flag.Parse()
	o := upnptest.Options{Name: *name, Addr: *listen, NoGapless: *noGapless, AutoAdvance: true, Lag: *lag}
	if *wiim {
		o.TrackURIPlaceholder, o.StoppedAtDuration, o.SeekGlitch, o.StalePosition, o.SeekPlays =
			"THIRD-DLNA", true, true, true, true
	}
	r := upnptest.New(o)
	defer r.Close()
	fmt.Printf("fake renderer %q at %s\n", *name, r.Location())
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	<-sig
}
