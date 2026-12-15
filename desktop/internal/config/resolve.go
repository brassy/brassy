package config

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"

	"github.com/brassy/player/slim"
)

// Discover finds Slimproto servers: by broadcast when to is the zero address, otherwise by asking
// to only. slim.Discover with a fixed wait fits it; tests pass a fake.
type Discover func(ctx context.Context, to netip.Addr) ([]slim.Server, error)

// ErrNoServer means discovery found no Brassy server.
var ErrNoServer = errors.New("no Brassy server found on the network")

// Resolve fills in Server and HTTP when either is missing and reports whether it changed them.
// With neither, the first server discovery finds gives both. With HTTP only, Server is its host.
// With Server only, the server is asked for its HTTP port.
func (c *Config) Resolve(ctx context.Context, discover Discover) (changed bool, err error) {
	switch {
	case c.Server != "" && c.HTTP != "":
		return false, nil
	case c.HTTP != "":
		u, err := ParseHTTP(c.HTTP)
		if err != nil {
			return false, err
		}
		c.Server = u.Hostname()
		return true, nil
	}

	var to netip.Addr
	if c.Server != "" {
		if to, err = lookup(ctx, serverHost(c.Server)); err != nil {
			return false, err
		}
	}
	found, err := discover(ctx, to)
	if err != nil {
		return false, fmt.Errorf("discovery: %w", err)
	}
	if len(found) == 0 {
		if to.IsValid() {
			return false, fmt.Errorf(
				"the Brassy server at %s didn't answer discovery; give its http://host:port address instead",
				c.Server,
			)
		}
		return false, ErrNoServer
	}
	srv := found[0]
	if srv.JSONPort == 0 {
		return false, fmt.Errorf("%s didn't report its HTTP port; give its http://host:port address instead", srv)
	}
	if c.Server == "" {
		c.Server = srv.Addr.String()
	}
	host := serverHost(c.Server)
	c.HTTP = (&url.URL{Scheme: "http", Host: net.JoinHostPort(host, strconv.Itoa(srv.JSONPort))}).String()
	return true, nil
}

// serverHost returns the host of a Server value, which may carry a Slimproto port.
func serverHost(s string) string {
	if h, _, err := net.SplitHostPort(s); err == nil {
		return h
	}
	return s
}

func lookup(ctx context.Context, host string) (netip.Addr, error) {
	if a, err := netip.ParseAddr(host); err == nil {
		return a.Unmap(), nil
	}
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip4", host)
	if err != nil {
		return netip.Addr{}, fmt.Errorf("cannot resolve %s: %w", host, err)
	}
	if len(addrs) == 0 {
		return netip.Addr{}, fmt.Errorf("cannot resolve %s", host)
	}
	return addrs[0].Unmap(), nil
}
