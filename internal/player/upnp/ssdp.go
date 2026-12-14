package upnp

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// SSDP multicast group (UDA 1.1, section 1).
var ssdpAddr = &net.UDPAddr{IP: net.IPv4(239, 255, 255, 250), Port: 1900}

// Announcement is a discovery message: a search response or a NOTIFY.
type Announcement struct {
	Location string
	USN      string
	Type     string // ST (search responses) or NT (notifications)
	MaxAge   time.Duration
	ByeBye   bool
	Server   string
}

// UDN returns the uuid part of the USN ("uuid:xyz::urn:..." -> "uuid:xyz").
func (a Announcement) UDN() string {
	udn, _, _ := strings.Cut(a.USN, "::")
	return udn
}

// parseSSDP parses an SSDP datagram (an HTTP-over-UDP request or response).
func parseSSDP(data []byte) (Announcement, bool) {
	var a Announcement
	rd := bufio.NewReader(bytes.NewReader(data))
	line, err := rd.ReadString('\n')
	if err != nil && line == "" {
		return a, false
	}
	line = strings.TrimSpace(line)
	isResponse := strings.HasPrefix(line, "HTTP/1.1 200")
	isNotify := strings.HasPrefix(line, "NOTIFY ")
	if !isResponse && !isNotify {
		return a, false
	}
	hdr := http.Header{}
	for {
		l, err := rd.ReadString('\n')
		l = strings.TrimSpace(l)
		if l != "" {
			if k, v, ok := strings.Cut(l, ":"); ok {
				hdr.Add(strings.TrimSpace(k), strings.TrimSpace(v))
			}
		}
		if err != nil || l == "" {
			break
		}
	}
	a.Location = hdr.Get("Location")
	a.USN = hdr.Get("Usn")
	a.Server = hdr.Get("Server")
	if isResponse {
		a.Type = hdr.Get("St")
	} else {
		a.Type = hdr.Get("Nt")
		a.ByeBye = strings.EqualFold(hdr.Get("Nts"), "ssdp:byebye")
	}
	a.MaxAge = parseMaxAge(hdr.Get("Cache-Control"))
	if a.USN == "" || (!a.ByeBye && a.Location == "") {
		return a, false
	}
	return a, true
}

func parseMaxAge(cc string) time.Duration {
	for _, part := range strings.Split(cc, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if ok && strings.EqualFold(strings.TrimSpace(k), "max-age") {
			if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n > 0 {
				return time.Duration(n) * time.Second
			}
		}
	}
	return 1800 * time.Second
}

// mSearch builds an M-SEARCH request for search target st with an MX of mx seconds.
func mSearch(st string, mx int) []byte {
	return []byte(
		fmt.Sprintf(
			"M-SEARCH * HTTP/1.1\r\nHOST: 239.255.255.250:1900\r\nMAN: \"ssdp:discover\"\r\nMX: %d\r\nST: %s\r\nUSER-AGENT: brassyd/1 UPnP/1.1 brassyd/1\r\n\r\n",
			mx,
			st,
		),
	)
}

// Search sends M-SEARCH for st from every usable IPv4 interface and delivers
// responses to fn until ctx is done. A short burst of repeats makes up for UDP loss.
func Search(ctx context.Context, st string, ifaces []net.IP, fn func(Announcement, net.Addr)) error {
	if len(ifaces) == 0 {
		ifaces = []net.IP{net.IPv4zero}
	}
	var conns []*net.UDPConn
	for _, ip := range ifaces {
		c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: ip})
		if err != nil {
			continue
		}
		conns = append(conns, c)
	}
	if len(conns) == 0 {
		return fmt.Errorf("ssdp: no usable interface for M-SEARCH")
	}
	done := make(chan struct{})
	for _, c := range conns {
		go func(c *net.UDPConn) {
			defer func() { done <- struct{}{} }()
			buf := make([]byte, 8192)
			for {
				n, from, err := c.ReadFrom(buf)
				if err != nil {
					return
				}
				if a, ok := parseSSDP(buf[:n]); ok {
					fn(a, from)
				}
			}
		}(c)
	}
	msg := mSearch(st, 2)
	for i := 0; i < 3; i++ {
		for _, c := range conns {
			_, _ = c.WriteTo(msg, ssdpAddr)
		}
		select {
		case <-ctx.Done():
		case <-time.After(300 * time.Millisecond):
			continue
		}
		break
	}
	<-ctx.Done()
	for _, c := range conns {
		c.Close()
	}
	for range conns {
		<-done
	}
	return nil
}

// Listen receives NOTIFY announcements on the SSDP multicast group until ctx is done.
func Listen(ctx context.Context, ifi *net.Interface, fn func(Announcement, net.Addr)) error {
	c, err := net.ListenMulticastUDP("udp4", ifi, ssdpAddr)
	if err != nil {
		return fmt.Errorf("ssdp listen: %w", err)
	}
	go func() {
		<-ctx.Done()
		c.Close()
	}()
	buf := make([]byte, 8192)
	for {
		n, from, err := c.ReadFrom(buf)
		if err != nil {
			if ctx.Err() != nil {
				return nil //nolint:nilerr // the socket was closed because ctx ended
			}
			return err
		}
		if a, ok := parseSSDP(buf[:n]); ok {
			fn(a, from)
		}
	}
}
