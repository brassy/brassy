package main

import (
	"net"
	"strconv"
	"strings"
	"testing"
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
