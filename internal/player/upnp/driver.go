package upnp

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/brassy/brassy/internal/netutil"
	"github.com/brassy/brassy/internal/playback"
)

// Options configure the control point driver.
type Options struct {
	Log      zerolog.Logger
	Registry *playback.Registry
	// Mux receives the GENA callback handler at EventPath.
	Mux *http.ServeMux
	// LANOnly refuses GENA notifications from clients outside the local network.
	LANOnly bool
	// CallbackBase returns this server's base URL (http://ip:port) as reachable from remote.
	CallbackBase func(remote netip.Addr) string
	// SearchInterval is how often to re-send M-SEARCH (default 5 minutes).
	SearchInterval time.Duration
	// StartupRetries are the gaps between extra searches after start-up, sent only while a
	// renderer seen in an earlier run is still offline (default 10 s, 20 s, 30 s).
	StartupRetries []time.Duration
	// Interfaces are the local IPv4 addresses to search from (default: all).
	Interfaces []net.IP
	// Client is the HTTP client for SOAP, GENA and descriptions.
	Client *http.Client
	// DisableListen turns off the SSDP NOTIFY listener on UDP 1900.
	DisableListen bool
	// Static lists device description URLs to add without discovery.
	Static []string
}

// Driver discovers MediaRenderers and registers them as players.
type Driver struct {
	o   Options
	log zerolog.Logger
	hub *eventHub

	mu        sync.Mutex
	renderers map[string]*entry // keyed by UDN
	pending   map[string]bool   // UDNs whose description is being fetched
	failing   map[string]bool   // locations whose last description fetch failed
	searchNow chan struct{}
}

type entry struct {
	r        *Renderer
	location string
	expires  time.Time
}

// NewDriver creates a driver and registers its GENA callback handler on o.Mux.
func NewDriver(o Options) *Driver {
	if o.Client == nil {
		// Embedded UPnP stacks often close idle connections abruptly, so each
		// request uses a fresh connection.
		o.Client = &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{
			DisableKeepAlives: true,
			Proxy:             nil,
		}}
	}
	if o.SearchInterval <= 0 {
		o.SearchInterval = 5 * time.Minute
	}
	if o.StartupRetries == nil {
		o.StartupRetries = []time.Duration{10 * time.Second, 20 * time.Second, 30 * time.Second}
	}
	d := &Driver{
		o:         o,
		log:       o.Log.With().Str("component", "upnp").Logger(),
		hub:       newEventHub(),
		renderers: map[string]*entry{},
		pending:   map[string]bool{},
		failing:   map[string]bool{},
		searchNow: make(chan struct{}, 1),
	}
	if o.Mux != nil {
		o.Mux.Handle("NOTIFY "+EventPath+"{udn}/{service}", netutil.LANOnly(o.LANOnly, d.hub))
	}
	if o.Registry != nil {
		o.Registry.AddDiscoverer(func(context.Context) { d.Discover() })
	}
	return d
}

// Discover triggers an immediate M-SEARCH.
func (d *Driver) Discover() {
	select {
	case d.searchNow <- struct{}{}:
	default:
	}
}

// Run searches for renderers and keeps the registry up to date until ctx is done.
func (d *Driver) Run(ctx context.Context) error {
	if !d.o.DisableListen {
		go func() {
			if err := Listen(ctx, nil, func(a Announcement, from net.Addr) { d.announce(ctx, a) }); err != nil {
				d.log.Warn().Err(err).Msg("SSDP NOTIFY listener unavailable; relying on periodic searches")
			}
		}()
	}
	d.search(ctx)
	searchTick := time.NewTicker(d.o.SearchInterval)
	defer searchTick.Stop()
	expiry := time.NewTicker(30 * time.Second)
	defer expiry.Stop()
	// A single search can miss a renderer that is busy or drops the UDP reply, and the
	// next one is minutes away, so search again soon while a known renderer is missing.
	retries := d.o.StartupRetries
	var retry <-chan time.Time
	if len(retries) > 0 {
		retry = time.After(retries[0])
	}
	for {
		select {
		case <-ctx.Done():
			d.closeAll()
			return nil
		case <-retry:
			retry, retries = nil, retries[1:]
			if missing := d.missingKnown(); len(missing) > 0 {
				d.log.Info().Strs("devices", missing).Msg("known renderers still offline; searching again")
				d.search(ctx)
				if len(retries) > 0 {
					retry = time.After(retries[0])
				}
			}
		case <-searchTick.C:
			d.search(ctx)
		case <-d.searchNow:
			d.search(ctx)
		case <-expiry.C:
			d.expire(ctx)
		}
	}
}

func (d *Driver) search(ctx context.Context) {
	d.log.Debug().Msg("searching for renderers")
	for _, loc := range d.o.Static {
		d.announce(
			ctx,
			Announcement{Location: loc, Type: MediaRenderer1, USN: "static:" + loc, MaxAge: 30 * time.Minute},
		)
	}
	sctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	go func() {
		err := Search(sctx, MediaRenderer1, d.o.Interfaces, func(a Announcement, from net.Addr) { d.announce(ctx, a) })
		if err != nil {
			d.log.Warn().Err(err).Msg("M-SEARCH failed")
		}
	}()
	<-sctx.Done()
}

func isRendererType(t string) bool {
	return strings.HasPrefix(t, "urn:schemas-upnp-org:device:MediaRenderer:") ||
		strings.HasPrefix(t, "urn:schemas-upnp-org:service:AVTransport:")
}

// announce handles a search response or NOTIFY.
func (d *Driver) announce(ctx context.Context, a Announcement) {
	udn := a.UDN()
	if strings.HasPrefix(a.USN, "static:") {
		d.mu.Lock()
		for _, e := range d.renderers {
			if e.location == a.Location {
				e.expires = time.Now().Add(a.MaxAge)
				d.mu.Unlock()
				return
			}
		}
		d.mu.Unlock()
		udn = a.USN
	}
	if a.ByeBye {
		d.mu.Lock()
		e, ok := d.renderers[udn]
		d.mu.Unlock()
		if ok {
			d.log.Info().Str("udn", udn).Msg("renderer said goodbye")
			d.remove(e.r)
		}
		return
	}
	if !isRendererType(a.Type) {
		return
	}
	d.mu.Lock()
	if e, ok := d.renderers[udn]; ok && e.location == a.Location {
		e.expires = time.Now().Add(a.MaxAge)
		d.mu.Unlock()
		return
	}
	if d.pending[udn] {
		d.mu.Unlock()
		return
	}
	d.pending[udn] = true
	d.mu.Unlock()
	go func() {
		defer func() {
			d.mu.Lock()
			delete(d.pending, udn)
			d.mu.Unlock()
		}()
		d.addLogged(ctx, a)
	}()
}

// addLogged adds a renderer and reports a failure once per location until it succeeds,
// so a device that answers searches but never serves its description doesn't flood the log.
func (d *Driver) addLogged(ctx context.Context, a Announcement) {
	err := d.add(ctx, a)
	d.mu.Lock()
	warned := d.failing[a.Location]
	if err != nil {
		d.failing[a.Location] = true
	} else {
		delete(d.failing, a.Location)
	}
	d.mu.Unlock()
	switch {
	case err == nil:
	case warned:
		d.log.Debug().Err(err).Str("location", a.Location).Msg("renderer description still unavailable")
	default:
		d.log.Warn().Err(err).Str("location", a.Location).Str("usn", a.USN).Msg("cannot read renderer description")
	}
}

// missingKnown returns the UPnP devices seen in an earlier run that are not online now.
func (d *Driver) missingKnown() []string {
	if d.o.Registry == nil {
		return nil
	}
	var out []string
	for _, dev := range d.o.Registry.List() {
		if dev.Driver == "upnp" && !dev.Online {
			out = append(out, dev.Name)
		}
	}
	return out
}

// Add registers the renderer described at location; it is used by discovery
// and by tests that point the driver at a known device.
func (d *Driver) Add(ctx context.Context, location string) error {
	return d.add(ctx, Announcement{Location: location, MaxAge: 30 * time.Minute})
}

func (d *Driver) add(ctx context.Context, a Announcement) error {
	fctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	desc, err := FetchDescription(fctx, d.o.Client, a.Location)
	cancel()
	if err != nil {
		return err
	}
	callback := ""
	if d.o.CallbackBase != nil {
		if u, err := url.Parse(a.Location); err == nil {
			if ip, err := netip.ParseAddr(u.Hostname()); err == nil {
				callback = d.o.CallbackBase(ip)
			}
		}
	}
	d.mu.Lock()
	old := d.renderers[desc.UDN]
	d.mu.Unlock()
	if old != nil {
		d.remove(old.r)
	}
	r := newRenderer(ctx, desc, rendererOptions{
		Client: d.o.Client, Log: d.log, Hub: d.hub, Callback: callback,
		OnGone: func(r *Renderer) {
			d.log.Info().Str("udn", r.ID()).Msg("renderer stopped responding")
			d.remove(r)
		},
	})
	d.mu.Lock()
	d.renderers[desc.UDN] = &entry{r: r, location: a.Location, expires: time.Now().Add(a.MaxAge)}
	d.mu.Unlock()
	d.log.Info().Str("name", desc.FriendlyName).Str("model", desc.ModelName).Str("manufacturer", desc.Manufacturer).
		Str("location", a.Location).
		Bool("gapless", r.caps.Gapless).Strs("formats", r.caps.Formats).Msg("found renderer")
	if d.o.Registry != nil {
		d.o.Registry.Online(ctx, r)
	}
	return nil
}

// remove takes a renderer offline.
func (d *Driver) remove(r *Renderer) {
	d.mu.Lock()
	if e, ok := d.renderers[r.ID()]; ok && e.r == r {
		delete(d.renderers, r.ID())
	}
	d.mu.Unlock()
	if d.o.Registry != nil {
		d.o.Registry.Offline(r.ID(), r)
	}
	_ = r.Close()
}

// expire checks renderers whose announcement has run out.
func (d *Driver) expire(ctx context.Context) {
	now := time.Now()
	d.mu.Lock()
	var stale []*entry
	for _, e := range d.renderers {
		if now.After(e.expires) {
			stale = append(stale, e)
		}
	}
	d.mu.Unlock()
	for _, e := range stale {
		c, cancel := context.WithTimeout(ctx, 3*time.Second)
		_, err := FetchDescription(c, d.o.Client, e.location)
		cancel()
		if err != nil {
			d.log.Info().Str("udn", e.r.ID()).Msg("renderer expired")
			d.remove(e.r)
			continue
		}
		d.mu.Lock()
		e.expires = now.Add(30 * time.Minute)
		d.mu.Unlock()
	}
}

func (d *Driver) closeAll() {
	d.mu.Lock()
	all := make([]*Renderer, 0, len(d.renderers))
	for _, e := range d.renderers {
		all = append(all, e.r)
	}
	d.mu.Unlock()
	for _, r := range all {
		d.remove(r)
	}
}
