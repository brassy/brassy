package main

import (
	"context"
	"net"
	"net/netip"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/tallica/music-client/slim"

	"github.com/tallica/music-server/desktop/internal/config"
)

func TestListenRefusesATakenPort(t *testing.T) {
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := probe.Addr().(*net.TCPAddr).Port
	_ = probe.Close()

	lns, err := listen(port)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		for _, ln := range lns {
			_ = ln.Close()
		}
	}()
	var got []string
	for _, ln := range lns {
		got = append(got, ln.Addr().(*net.TCPAddr).IP.String())
	}
	want := []string{"127.0.0.1"}
	if ipv6Loopback() {
		want = append(want, "::1")
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("listening on %v, want %v", got, want)
	}
	if _, err := listen(port); err == nil || !strings.Contains(err.Error(), "port "+strconv.Itoa(port)+" is in use") {
		t.Errorf("second listen: err = %v, want port %d is in use", err, port)
	}
}

// ipv6Loopback reports whether this system can listen on ::1.
func ipv6Loopback() bool {
	ln, err := net.Listen("tcp", "[::1]:0")
	if err != nil {
		return false
	}
	_ = ln.Close()
	return true
}

func TestSetupDoesNotSaveAPortItCannotBind(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = taken.Close() }()
	port := taken.Addr().(*net.TCPAddr).Port

	path := filepath.Join(t.TempDir(), "config.json")
	saved := config.Config{
		Server: "192.168.1.10",
		HTTP:   "http://192.168.1.10:8080",
		MAC:    "02:00:00:00:00:01",
		Port:   config.DefaultPort,
	}
	if err := saved.Save(path); err != nil {
		t.Fatal(err)
	}
	noDiscovery := func(context.Context, netip.Addr) ([]slim.Server, error) {
		t.Error("discovery ran with a saved server")
		return nil, nil
	}

	if _, _, err := setup(context.Background(), path, config.Overrides{Port: port}, noDiscovery); err == nil {
		t.Fatal("setup with a taken port: err = nil")
	}
	got, _, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != saved {
		t.Errorf("config after a failed bind = %+v, want %+v", got, saved)
	}
}
