package events

import (
	"context"
	"testing"
	"time"
)

func TestPublishSubscribe(t *testing.T) {
	b := New()
	s := b.Subscribe(10)
	defer s.Close()
	b.Publish(Event{Type: LibraryChanged, Data: 1})
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	e, err := s.Next(ctx)
	if err != nil || e.Type != LibraryChanged || e.TS == 0 {
		t.Fatalf("got %+v, %v", e, err)
	}
}

func TestCoalesceAndDrop(t *testing.T) {
	b := New()
	s := b.Subscribe(2)
	defer s.Close()
	b.Publish(Event{Type: PlayerState, Key: "p:a", Data: 1})
	b.Publish(Event{Type: PlayerState, Key: "p:a", Data: 2})
	b.Publish(Event{Type: QueueChanged, Data: 3})
	b.Publish(Event{Type: QueueChanged, Data: 4}) // drops the oldest (player state 2)
	ctx := context.Background()
	e1, _ := s.Next(ctx)
	e2, _ := s.Next(ctx)
	if e1.Data != 3 || e2.Data != 4 || s.Dropped() != 1 {
		t.Fatalf("got %v %v dropped=%d", e1.Data, e2.Data, s.Dropped())
	}

	s2 := b.Subscribe(5)
	defer s2.Close()
	b.Publish(Event{Type: PlayerState, Key: "p:a", Data: 5})
	b.Publish(Event{Type: PlayerState, Key: "p:a", Data: 6})
	e, _ := s2.Next(ctx)
	if e.Data != 6 {
		t.Fatalf("coalesced event = %v, want 6", e.Data)
	}
}

func TestFilterAndClose(t *testing.T) {
	b := New()
	s := b.Subscribe(5)
	s.SetFilter(func(e Event) bool { return e.Device == "x" })
	b.Publish(Event{Type: PlayerState, Device: "y"})
	b.Publish(Event{Type: PlayerState, Device: "x"})
	e, _ := s.Next(context.Background())
	if e.Device != "x" {
		t.Fatalf("filter let through %q", e.Device)
	}
	s.Close()
	b.Publish(Event{Type: PlayerState, Device: "x"})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := s.Next(ctx); err == nil {
		t.Fatal("closed subscriber received an event")
	}
}
