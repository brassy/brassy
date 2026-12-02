package slimproto

import (
	"net"
	"testing"
)

func TestAllowed(t *testing.T) {
	lan := &Server{o: Options{LANOnly: true}}
	open := &Server{o: Options{}}
	cases := []struct {
		addr net.Addr
		lan  bool
	}{
		{&net.TCPAddr{IP: net.ParseIP("192.0.2.10"), Port: 3483}, false}, // documentation range, not private
		{&net.TCPAddr{IP: net.ParseIP("203.0.113.5"), Port: 9090}, false},
		{&net.UDPAddr{IP: net.ParseIP("198.51.100.7"), Port: 3483}, false},
		{&net.TCPAddr{IP: net.ParseIP("192.168.1.10"), Port: 3483}, true},
		{&net.TCPAddr{IP: net.ParseIP("10.0.0.2"), Port: 9090}, true},
		{&net.UDPAddr{IP: net.ParseIP("fe80::1"), Port: 3483}, true},
		{&net.TCPAddr{IP: net.ParseIP("::ffff:127.0.0.1"), Port: 3483}, true},
		{&net.UnixAddr{Name: "/tmp/x", Net: "unix"}, false},
	}
	for _, c := range cases {
		if got := lan.allowed(c.addr); got != c.lan {
			t.Errorf("LANOnly allowed(%v) = %v, want %v", c.addr, got, c.lan)
		}
		if !open.allowed(c.addr) {
			t.Errorf("without LANOnly, allowed(%v) = false", c.addr)
		}
	}
}
