// Package upnpcd is the UPnP MediaServer: the device description, ContentDirectory
// and ConnectionManager services, and SSDP advertisement, so UPnP apps (the WiiM Home
// app, BubbleUPnP, VLC) can browse the library and stream from it.
//
// It is written from the public UPnP Forum specifications: UPnP Device Architecture
// 1.1, ContentDirectory:1 and ConnectionManager:1.
package upnpcd

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/http"
	"net/netip"

	"github.com/rs/zerolog"

	"github.com/brassy/brassy/internal/library"
	"github.com/brassy/brassy/internal/netutil"
	"github.com/brassy/brassy/internal/store"
)

// HTTP paths of the device. The description path is what SSDP advertises.
const (
	basePath        = "/upnp/ms"
	descriptionPath = basePath + "/desc.xml"
)

// Options configure the MediaServer.
type Options struct {
	Log     zerolog.Logger
	DB      *store.DB
	Library *library.Service
	// Name is the friendly name apps show for the server.
	Name    string
	Version string
	// Advertise is the address announced over SSDP; Port is the HTTP port.
	Advertise netip.Addr
	Port      int
	// LANOnly rejects HTTP requests from outside the local network.
	LANOnly bool
}

// Server is the MediaServer device.
type Server struct {
	o      Options
	log    zerolog.Logger
	udn    string
	events *events
}

// New loads (or creates) the device's UDN, which stays the same across restarts so
// apps keep recognizing the server.
func New(ctx context.Context, o Options) (*Server, error) {
	udn, err := store.GetKV(ctx, o.DB.R, "mediaserver_udn")
	if err != nil {
		return nil, err
	}
	if udn == "" {
		udn = newUDN()
		if err := store.SetKV(ctx, o.DB.W, "mediaserver_udn", udn); err != nil {
			return nil, err
		}
	}
	return &Server{o: o, log: o.Log.With().Str("component", "mediaserver").Logger(), udn: udn, events: newEvents()}, nil
}

// UDN returns the device's unique device name ("uuid:…").
func (s *Server) UDN() string { return s.udn }

// Register adds the device's HTTP handlers to mux.
func (s *Server) Register(mux *http.ServeMux) {
	h := func(f http.HandlerFunc) http.Handler { return netutil.LANOnly(s.o.LANOnly, s.logRequests(f)) }
	mux.Handle("GET "+descriptionPath, h(s.serveDescription))
	for _, svc := range services {
		mux.Handle("GET "+svc.scpdPath(), h(func(w http.ResponseWriter, r *http.Request) { serveSCPD(w, svc) }))
		mux.Handle(
			"POST "+svc.controlPath(),
			h(func(w http.ResponseWriter, r *http.Request) { s.serveControl(w, r, svc) }),
		)
		mux.Handle(
			"SUBSCRIBE "+svc.eventPath(),
			h(func(w http.ResponseWriter, r *http.Request) { s.serveSubscribe(w, r, svc) }),
		)
		mux.Handle(
			"UNSUBSCRIBE "+svc.eventPath(),
			h(func(w http.ResponseWriter, r *http.Request) { s.serveUnsubscribe(w, r, svc) }),
		)
	}
	// Anything else under the device's path is answered here, so unexpected requests
	// from clients are logged instead of falling through to the web UI.
	mux.Handle(basePath+"/", h(http.NotFound))
}

// logRequests logs each request at debug level: interoperability problems with
// UPnP clients are found by seeing what they ask for.
func (s *Server) logRequests(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next(rec, r)
		s.log.Debug().Str("method", r.Method).Str("path", r.URL.Path).Str("remote", r.RemoteAddr).
			Str("agent", r.UserAgent()).Str("soapaction", r.Header.Get("Soapaction")).Int("status", rec.status).
			Msg("UPnP request")
	}
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// Run advertises the device over SSDP until ctx is done.
func (s *Server) Run(ctx context.Context) error {
	s.log.Info().Str("name", s.o.Name).Str("udn", s.udn).Msg("UPnP media server started")
	go s.watchUpdates(ctx)
	return s.advertise(ctx)
}

// location returns the description URL as reachable from remote.
func (s *Server) location(remote netip.Addr) string {
	addr := s.o.Advertise
	if remote.IsValid() {
		addr = netutil.AddressFor(remote, s.o.Advertise)
	}
	return "http://" + netip.AddrPortFrom(addr, uint16(s.o.Port)).String() + descriptionPath
}

// newUDN returns a random (version 4) UUID as a UDN.
func newUDN() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("uuid:%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
