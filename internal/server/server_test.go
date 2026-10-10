package server

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

// A connection that never sends a request (browsers open spare ones ahead of time)
// must not hold up shutdown.
func TestShutdownWithIdleNewConnection(t *testing.T) {
	s := New("127.0.0.1:0", zerolog.Nop())
	if err := s.Listen(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx) }()
	c, err := net.Dial("tcp", s.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	time.Sleep(100 * time.Millisecond)

	start := time.Now()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("server did not stop")
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("shutdown took %v with a connection that sent no request", d)
	}
}
