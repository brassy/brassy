package upnpcd

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"math/rand/v2"
	"net"
	"net/http"
	"net/netip"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/brassy/brassy/internal/netutil"
)

// SSDP advertisement (UPnP Device Architecture 1.1, section 1).
var ssdpGroup = &net.UDPAddr{IP: net.IPv4(239, 255, 255, 250), Port: 1900}

const (
	maxAge = 30 * time.Minute
	// reannounce is well inside max-age, so a lost NOTIFY does not make the device expire.
	reannounce = 14 * time.Minute
	// ssdpSendTimeout bounds sending one round of announcements.
	ssdpSendTimeout = 2 * time.Second
	// maxMX caps the response delay a search may ask for.
	maxMX = 5
)

// target is one notification type and its unique service name.
type target struct{ nt, usn string }

// targets lists what the device announces: the root device, the device itself,
// its type and each service type (section 1.2.2).
func (s *Server) targets() []target {
	t := make([]target, 0, 3+len(services))
	t = append(t,
		target{"upnp:rootdevice", s.udn + "::upnp:rootdevice"},
		target{s.udn, s.udn},
		target{mediaServerType, s.udn + "::" + mediaServerType},
	)
	for _, svc := range services {
		t = append(t, target{svc.typ, s.udn + "::" + svc.typ})
	}
	return t
}

func (s *Server) serverHeader() string {
	return fmt.Sprintf("%s/1.0 UPnP/1.0 brassyd/%s", runtime.GOOS, s.o.Version)
}

// advertise announces the device, answers searches and says goodbye when ctx ends.
func (s *Server) advertise(ctx context.Context) error {
	if conn, err := net.ListenMulticastUDP("udp4", nil, ssdpGroup); err != nil {
		s.log.Warn().Err(err).Msg("SSDP listener unavailable; apps can only find the server through its announcements")
	} else {
		go func() {
			<-ctx.Done()
			conn.Close()
		}()
		go s.answerSearches(ctx, conn)
	}
	s.notify("ssdp:alive")
	tick := time.NewTicker(reannounce)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			s.notify("ssdp:byebye")
			return nil
		case <-tick.C:
			s.notify("ssdp:alive")
		}
	}
}

// notify multicasts one NOTIFY per target, twice, because UDP can drop them.
func (s *Server) notify(nts string) {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: s.o.Advertise.AsSlice()})
	if err != nil {
		s.log.Warn().Err(err).Msg("SSDP notify")
		return
	}
	defer conn.Close()
	// A send can block for good, for example when macOS denies the process Local
	// Network access, which would hold up shutdown.
	_ = conn.SetWriteDeadline(time.Now().Add(ssdpSendTimeout))
	for round := range 2 {
		if round > 0 {
			time.Sleep(200 * time.Millisecond)
		}
		for _, t := range s.targets() {
			if _, err := conn.WriteTo(s.notifyMessage(nts, t), ssdpGroup); err != nil {
				s.log.Debug().Err(err).Msg("SSDP notify")
				return
			}
		}
	}
	s.log.Debug().Str("nts", nts).Msg("SSDP announcement sent")
}

func (s *Server) notifyMessage(nts string, t target) []byte {
	var b bytes.Buffer
	b.WriteString("NOTIFY * HTTP/1.1\r\nHOST: 239.255.255.250:1900\r\n")
	if nts == "ssdp:alive" {
		fmt.Fprintf(&b, "CACHE-CONTROL: max-age=%d\r\n", int(maxAge.Seconds()))
		fmt.Fprintf(&b, "LOCATION: %s\r\n", s.location(netip.Addr{}))
		fmt.Fprintf(&b, "SERVER: %s\r\n", s.serverHeader())
	}
	fmt.Fprintf(&b, "NT: %s\r\nNTS: %s\r\nUSN: %s\r\n\r\n", t.nt, nts, t.usn)
	return b.Bytes()
}

// answerSearches replies to M-SEARCH requests received on the SSDP group.
func (s *Server) answerSearches(ctx context.Context, conn *net.UDPConn) {
	buf := make([]byte, 8192)
	for {
		n, from, err := conn.ReadFromUDPAddrPort(buf)
		if err != nil {
			if ctx.Err() == nil {
				s.log.Warn().Err(err).Msg("SSDP listener stopped")
			}
			return
		}
		remote := from.Addr().Unmap()
		if s.o.LANOnly && !netutil.IsLAN(remote) {
			continue
		}
		replies, mx := s.searchReplies(buf[:n], remote)
		if len(replies) == 0 {
			continue
		}
		// Spread replies over the MX window, as the spec asks, so many devices
		// answering at once do not flood the searcher.
		delay := time.Duration(rand.Int64N(int64(mx)*int64(time.Second) + 1))
		go func() {
			select {
			case <-ctx.Done():
				return
			case <-time.After(delay):
			}
			s.reply(from, replies)
		}()
	}
}

// reply sends search responses to the searcher. They go out from a unicast socket:
// the listener is bound to the multicast group address, which cannot be a source.
func (s *Server) reply(to netip.AddrPort, replies [][]byte) {
	conn, err := net.DialUDP("udp4", nil, net.UDPAddrFromAddrPort(to))
	if err != nil {
		s.log.Debug().Err(err).Msg("SSDP search response")
		return
	}
	defer conn.Close()
	for _, r := range replies {
		if _, err := conn.Write(r); err != nil {
			s.log.Debug().Err(err).Msg("SSDP search response")
			return
		}
	}
	s.log.Debug().Str("to", to.String()).Int("responses", len(replies)).Msg("answered SSDP search")
}

// searchReplies parses an M-SEARCH and returns the responses to send to remote, and
// the MX (maximum wait in seconds) it asked for. Anything else returns no replies.
func (s *Server) searchReplies(data []byte, remote netip.Addr) ([][]byte, int) {
	req, err := http.ReadRequest(bufio.NewReader(bytes.NewReader(data)))
	if err != nil || req.Method != "M-SEARCH" || req.Header.Get("Man") != `"ssdp:discover"` {
		return nil, 0
	}
	mx, err := strconv.Atoi(strings.TrimSpace(req.Header.Get("Mx")))
	if err != nil || mx < 0 {
		mx = 1
	}
	mx = min(mx, maxMX)
	st := strings.TrimSpace(req.Header.Get("St"))
	var replies [][]byte
	for _, t := range s.targets() {
		if st == "ssdp:all" || st == t.nt {
			replies = append(replies, s.searchResponse(t, remote))
		}
	}
	return replies, mx
}

func (s *Server) searchResponse(t target, remote netip.Addr) []byte {
	var b bytes.Buffer
	b.WriteString("HTTP/1.1 200 OK\r\n")
	fmt.Fprintf(&b, "CACHE-CONTROL: max-age=%d\r\n", int(maxAge.Seconds()))
	fmt.Fprintf(&b, "DATE: %s\r\n", time.Now().UTC().Format(http.TimeFormat))
	b.WriteString("EXT:\r\n")
	fmt.Fprintf(&b, "LOCATION: %s\r\n", s.location(remote))
	fmt.Fprintf(&b, "SERVER: %s\r\n", s.serverHeader())
	fmt.Fprintf(&b, "ST: %s\r\nUSN: %s\r\n\r\n", t.nt, t.usn)
	return b.Bytes()
}
