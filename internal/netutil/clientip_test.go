package netutil

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClientIP(t *testing.T) {
	c, err := NewClientIP([]string{"10.0.0.1", "172.16.0.0/12", " "})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, peer string
		xff        []string
		want       string
	}{
		{"direct client", "192.0.2.5:1234", nil, "192.0.2.5"},
		{"untrusted peer's header ignored", "192.0.2.5:1234", []string{"198.51.100.1"}, "192.0.2.5"},
		{"trusted proxy", "10.0.0.1:1234", []string{"198.51.100.1"}, "198.51.100.1"},
		{"spoofed left entries ignored", "10.0.0.1:1234", []string{"203.0.113.66, 198.51.100.1"}, "198.51.100.1"},
		{"chain of trusted proxies", "10.0.0.1:1234", []string{"198.51.100.1, 172.16.5.5"}, "198.51.100.1"},
		{"several header lines", "10.0.0.1:1234", []string{"203.0.113.66", "198.51.100.1"}, "198.51.100.1"},
		{"proxy without header", "10.0.0.1:1234", nil, "10.0.0.1"},
		{"only proxies: the peer, not a hop the client may have written", "10.0.0.1:1234", []string{"172.16.0.9"}, "10.0.0.1"},
		{"spoofed hop behind a client in a trusted range", "10.0.0.1:1234", []string{"203.0.113.66, 172.16.0.9"}, "203.0.113.66"},
		{"malformed hop", "10.0.0.1:1234", []string{"198.51.100.1, garbage"}, "10.0.0.1"},
		{"IPv4-mapped peer", "[::ffff:10.0.0.1]:1234", []string{"198.51.100.1"}, "198.51.100.1"},
		{"IPv6 client", "10.0.0.1:1234", []string{"2001:db8::1"}, "2001:db8::1"},
	} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = tc.peer
		for _, h := range tc.xff {
			r.Header.Add("X-Forwarded-For", h)
		}
		if got := c.Of(r).String(); got != tc.want {
			t.Errorf("%s: got %s, want %s", tc.name, got, tc.want)
		}
	}
	if _, err := NewClientIP([]string{"not-an-ip"}); err == nil {
		t.Error("bad proxy accepted")
	}
	if _, err := NewClientIP([]string{"10.0.0.0/33"}); err == nil {
		t.Error("bad prefix accepted")
	}
}

func TestFromTrustedProxy(t *testing.T) {
	c, _ := NewClientIP([]string{"10.0.0.1"})
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "10.0.0.1:1"
	if !c.FromTrustedProxy(r) {
		t.Error("trusted proxy not recognised")
	}
	r.RemoteAddr = "192.0.2.1:1"
	if c.FromTrustedProxy(r) {
		t.Error("untrusted peer taken for a proxy")
	}
}
