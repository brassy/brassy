package netutil

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
)

func TestIsLAN(t *testing.T) {
	for s, want := range map[string]bool{
		"192.168.1.10": true, "10.0.0.2": true, "172.16.5.4": true, "127.0.0.1": true,
		"169.254.1.1": true, "8.8.8.8": false, "::1": true, "fd00::1": true, "2001:db8::1": false,
	} {
		if got := IsLAN(netip.MustParseAddr(s)); got != want {
			t.Errorf("IsLAN(%s) = %v", s, got)
		}
	}
}

func TestLANOnly(t *testing.T) {
	h := LANOnly(true, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	for addr, want := range map[string]int{"192.168.1.10:5000": 200, "8.8.8.8:5000": 403} {
		req := httptest.NewRequest(http.MethodGet, "/stream/1", nil)
		req.RemoteAddr = addr
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("%s: %d, want %d", addr, rec.Code, want)
		}
	}
}

func TestAdvertiseConfigured(t *testing.T) {
	a, err := AdvertiseAddress("192.168.1.10")
	if err != nil || a.String() != "192.168.1.10" {
		t.Fatalf("%v %v", a, err)
	}
	if _, err := AdvertiseAddress("not-an-ip"); err == nil {
		t.Error("expected error")
	}
	if got := ifaceRank("eth0"); got >= ifaceRank("docker0") {
		t.Error("eth0 should rank before docker0")
	}
}
