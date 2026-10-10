// Package events is an in-process publish/subscribe bus with typed events.
//
// Every subscriber has a bounded queue. When a slow subscriber's queue is full,
// the oldest event is dropped. Events with a Key are coalesced: a newer event with
// the same key replaces the queued one, so subscribers always see the latest
// state snapshot even if they miss intermediate updates.
package events

import (
	"context"
	"sync"
	"time"
)

// Event types.
const (
	DeviceOnline   = "device.online"
	DeviceOffline  = "device.offline"
	DeviceUpdated  = "device.updated"
	PlayerState    = "player.state"
	QueueChanged   = "queue.changed"
	ScanProgress   = "scan.progress"
	LibraryChanged = "library.changed"
	// AnnotationsChanged is sent when stars or ratings change.
	AnnotationsChanged = "annotations.changed"
	BrowserCommand     = "browser.command"
)

// Event is one message on the bus.
type Event struct {
	Type string `json:"type"`
	Data any    `json:"data"`
	TS   int64  `json:"ts"`
	// Key coalesces queued events: a new event replaces a queued one with the same key.
	Key string `json:"-"`
	// Device, if set, lets subscribers filter by device.
	Device string `json:"-"`
}

// Bus fans events out to subscribers.
type Bus struct {
	mu   sync.RWMutex
	subs map[*Sub]struct{}
}

// New returns an empty bus.
func New() *Bus { return &Bus{subs: map[*Sub]struct{}{}} }

// Publish sends e to every subscriber. It never blocks.
func (b *Bus) Publish(e Event) {
	if e.TS == 0 {
		e.TS = time.Now().Unix()
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	for s := range b.subs {
		s.push(e)
	}
}

// Subscribe registers a subscriber with a queue of size buf (minimum 1).
// Call Close when done.
func (b *Bus) Subscribe(buf int) *Sub {
	s := &Sub{bus: b, max: max(buf, 1), ready: make(chan struct{}, 1)}
	b.mu.Lock()
	b.subs[s] = struct{}{}
	b.mu.Unlock()
	return s
}

// Sub is one subscriber.
type Sub struct {
	bus     *Bus
	mu      sync.Mutex
	queue   []Event
	max     int
	ready   chan struct{}
	closed  bool
	dropped int
	// Filter, if set, is consulted before queueing an event.
	filter func(Event) bool
}

// SetFilter installs a predicate; events for which it returns false are not queued.
func (s *Sub) SetFilter(f func(Event) bool) {
	s.mu.Lock()
	s.filter = f
	s.mu.Unlock()
}

func (s *Sub) push(e Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || (s.filter != nil && !s.filter(e)) {
		return
	}
	if e.Key != "" {
		for i := range s.queue {
			if s.queue[i].Key == e.Key {
				s.queue[i] = e
				s.signal()
				return
			}
		}
	}
	if len(s.queue) >= s.max {
		s.queue = s.queue[1:]
		s.dropped++
	}
	s.queue = append(s.queue, e)
	s.signal()
}

func (s *Sub) signal() {
	select {
	case s.ready <- struct{}{}:
	default:
	}
}

// Next blocks until an event is available or ctx is done.
func (s *Sub) Next(ctx context.Context) (Event, error) {
	for {
		s.mu.Lock()
		if len(s.queue) > 0 {
			e := s.queue[0]
			s.queue = s.queue[1:]
			s.mu.Unlock()
			return e, nil
		}
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return Event{}, ctx.Err()
		case <-s.ready:
		}
	}
}

// Dropped returns how many events were discarded because the queue was full.
func (s *Sub) Dropped() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dropped
}

// Close unsubscribes.
func (s *Sub) Close() {
	s.bus.mu.Lock()
	delete(s.bus.subs, s)
	s.bus.mu.Unlock()
	s.mu.Lock()
	s.closed = true
	s.queue = nil
	s.mu.Unlock()
}
