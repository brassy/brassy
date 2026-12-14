package main

import (
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/brassy/brassy/desktop/internal/config"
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
	got := make([]string, 0, len(lns))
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

	if _, _, _, err := setup(path, config.Overrides{Port: port}); err == nil {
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

func TestSetupLeavesSavingToTheConnector(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cfg, dirty, lns, err := setup(path, config.Overrides{Server: "192.168.1.10", Port: freePort(t)})
	if err != nil {
		t.Fatal(err)
	}
	for _, ln := range lns {
		_ = ln.Close()
	}
	if !dirty || cfg.Server != "192.168.1.10" {
		t.Errorf("setup = %+v, dirty %v; want the -server applied and dirty", cfg, dirty)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("setup saved the config before a server was found: %v", err)
	}
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().(*net.TCPAddr).Port
}
