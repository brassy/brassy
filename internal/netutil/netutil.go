// Package netutil detects the address advertised to devices and guards
// LAN-only endpoints.
package netutil

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
	"sort"
	"strings"
)

// Candidate is a usable local IPv4 address.
type Candidate struct {
	Interface string
	Addr      netip.Addr
	Prefix    netip.Prefix
}

// Candidates lists private IPv4 addresses on up, non-loopback interfaces,
// ordered with physical-looking interfaces (en*, eth*, wl*) first.
func Candidates() ([]Candidate, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var out []Candidate
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip, ok := netip.AddrFromSlice(ipn.IP)
			if !ok {
				continue
			}
			ip = ip.Unmap()
			if !ip.Is4() || !ip.IsPrivate() {
				continue
			}
			ones, _ := ipn.Mask.Size()
			out = append(out, Candidate{Interface: ifc.Name, Addr: ip, Prefix: netip.PrefixFrom(ip, ones).Masked()})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return ifaceRank(out[i].Interface) < ifaceRank(out[j].Interface) })
	return out, nil
}

func ifaceRank(name string) int {
	for i, p := range []string{"en", "eth", "wl", "br"} {
		if strings.HasPrefix(name, p) {
			return i
		}
	}
	if strings.HasPrefix(name, "docker") || strings.HasPrefix(name, "veth") || strings.HasPrefix(name, "utun") ||
		strings.HasPrefix(name, "tun") || strings.HasPrefix(name, "tailscale") || strings.HasPrefix(name, "zt") {
		return 100
	}
	return 10
}

// ErrNoAddress means no private IPv4 address was found.
var ErrNoAddress = errors.New("no private IPv4 address found; set advertise_address")

// AdvertiseAddress returns the configured address, or the first private IPv4
// address on an up, non-loopback interface.
func AdvertiseAddress(configured string) (netip.Addr, error) {
	if configured != "" {
		return netip.ParseAddr(configured)
	}
	cs, err := Candidates()
	if err != nil {
		return netip.Addr{}, err
	}
	if len(cs) == 0 {
		return netip.Addr{}, ErrNoAddress
	}
	return cs[0].Addr, nil
}

// AddressFor picks the local address on the same subnet as remote, falling back to def.
// Devices on a different subnet than the default interface get a reachable URL this way.
func AddressFor(remote netip.Addr, def netip.Addr) netip.Addr {
	cs, err := Candidates()
	if err != nil {
		return def
	}
	for _, c := range cs {
		if c.Prefix.Contains(remote.Unmap()) {
			return c.Addr
		}
	}
	return def
}

// IsLAN reports whether addr is loopback, private, or link-local.
func IsLAN(addr netip.Addr) bool {
	addr = addr.Unmap()
	return addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast()
}

// RemoteAddr parses the request's remote IP.
func RemoteAddr(r *http.Request) (netip.Addr, bool) {
	ap, err := netip.ParseAddrPort(r.RemoteAddr)
	if err == nil {
		return ap.Addr(), true
	}
	a, err := netip.ParseAddr(r.RemoteAddr)
	return a, err == nil
}

// LANOnly rejects requests from non-LAN source addresses when enabled.
func LANOnly(enabled bool, next http.Handler) http.Handler {
	if !enabled {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a, ok := RemoteAddr(r); !ok || !IsLAN(a) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}
