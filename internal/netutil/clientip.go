package netutil

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
)

// ParsePrefixes parses IP addresses and CIDR prefixes ("192.0.2.1", "10.0.0.0/8", "fd00::/8").
// A plain address becomes a single-address prefix.
func ParsePrefixes(list []string) ([]netip.Prefix, error) {
	out := make([]netip.Prefix, 0, len(list))
	for _, s := range list {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if strings.Contains(s, "/") {
			p, err := netip.ParsePrefix(s)
			if err != nil {
				return nil, fmt.Errorf("%q is not an IP address or CIDR prefix", s)
			}
			out = append(out, p.Masked())
			continue
		}
		a, err := netip.ParseAddr(s)
		if err != nil {
			return nil, fmt.Errorf("%q is not an IP address or CIDR prefix", s)
		}
		a = a.Unmap()
		out = append(out, netip.PrefixFrom(a, a.BitLen()))
	}
	return out, nil
}

// ClientIP finds the address of the client that sent a request, believing X-Forwarded-For only
// when the request comes straight from a trusted proxy.
type ClientIP struct {
	trusted []netip.Prefix
}

// NewClientIP returns a ClientIP that trusts the given proxies (see ParsePrefixes).
func NewClientIP(trustedProxies []string) (*ClientIP, error) {
	p, err := ParsePrefixes(trustedProxies)
	if err != nil {
		return nil, err
	}
	return &ClientIP{trusted: p}, nil
}

func (c *ClientIP) isTrusted(a netip.Addr) bool {
	for _, p := range c.trusted {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// FromTrustedProxy reports whether r came straight from one of the trusted proxies.
func (c *ClientIP) FromTrustedProxy(r *http.Request) bool {
	peer := PeerAddr(r)
	return peer.IsValid() && c.isTrusted(peer)
}

// Of returns the client address of r: the TCP peer, or, when the peer is a trusted proxy, the
// rightmost X-Forwarded-For address that is not itself a trusted proxy. Addresses further left
// were written by the client and could be anything, so they are never used. If every address
// is a trusted proxy, the client's own entry cannot be told apart from ones it made up, so the
// peer is returned. It returns the zero Addr if the peer address cannot be parsed.
func (c *ClientIP) Of(r *http.Request) netip.Addr {
	peer := PeerAddr(r)
	if !peer.IsValid() || !c.isTrusted(peer) {
		return peer
	}
	var hops []string
	for _, h := range r.Header.Values("X-Forwarded-For") {
		hops = append(hops, strings.Split(h, ",")...)
	}
	for _, hop := range slices.Backward(hops) {
		a, err := netip.ParseAddr(strings.TrimSpace(hop))
		if err != nil {
			break // a malformed hop: nothing to its left can be trusted
		}
		if a = a.Unmap(); !c.isTrusted(a) {
			return a
		}
	}
	return peer
}

// PeerAddr returns the TCP peer address of r, or the zero Addr.
func PeerAddr(r *http.Request) netip.Addr {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	a, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}
	}
	return a.Unmap()
}
