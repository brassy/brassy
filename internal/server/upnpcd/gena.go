package upnpcd

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tallica/music-server/internal/netutil"
	"github.com/tallica/music-server/internal/store"
)

// Eventing (GENA), UPnP Device Architecture 1.1, section 4.
const (
	maxSubscriptionTimeout = 30 * time.Minute
	maxSubscriptions       = 64
	// updateCheckInterval is how often SystemUpdateID is checked while someone is
	// subscribed. It also keeps events within the spec's maximum rate for it (0.5 Hz).
	updateCheckInterval = 2 * time.Second
	notifyTimeout       = 5 * time.Second
)

type subscription struct {
	sid       string
	svc       *service
	callbacks []string
	expires   time.Time
	seq       uint32
	queue     chan []byte // event bodies, delivered in order by one goroutine
}

// events holds the subscriptions and the last SystemUpdateID sent.
type events struct {
	mu         sync.Mutex
	subs       map[string]*subscription
	lastUpdate int64
	client     *http.Client
}

func newEvents() *events {
	return &events{subs: map[string]*subscription{},
		client: &http.Client{Timeout: notifyTimeout, Transport: &http.Transport{DisableKeepAlives: true, Proxy: nil}}}
}

// serveSubscribe handles SUBSCRIBE: a new subscription (CALLBACK and NT) or a
// renewal (SID).
func (s *Server) serveSubscribe(w http.ResponseWriter, r *http.Request, svc *service) {
	sid, callback, nt := r.Header.Get("Sid"), r.Header.Get("Callback"), r.Header.Get("Nt")
	timeout := parseTimeout(r.Header.Get("Timeout"))
	ev := s.events
	if sid != "" {
		if callback != "" || nt != "" {
			http.Error(w, "SID with CALLBACK or NT", http.StatusBadRequest)
			return
		}
		ev.mu.Lock()
		sub, ok := ev.subs[sid]
		if ok && sub.svc == svc {
			sub.expires = time.Now().Add(timeout)
		}
		ev.mu.Unlock()
		if !ok || sub.svc != svc {
			http.Error(w, "unknown subscription", http.StatusPreconditionFailed)
			return
		}
		s.writeSubscribed(w, sid, timeout)
		return
	}
	if nt != "upnp:event" {
		http.Error(w, "NT must be upnp:event", http.StatusPreconditionFailed)
		return
	}
	remote, _ := netutil.RemoteAddr(r)
	callbacks := parseCallbacks(callback, remote.Unmap())
	if len(callbacks) == 0 {
		http.Error(w, "no usable CALLBACK", http.StatusPreconditionFailed)
		return
	}
	sub := &subscription{sid: newUDN(), svc: svc, callbacks: callbacks, expires: time.Now().Add(timeout),
		queue: make(chan []byte, 16)}
	ev.mu.Lock()
	ev.expire(time.Now())
	if len(ev.subs) >= maxSubscriptions {
		ev.mu.Unlock()
		http.Error(w, "too many subscriptions", http.StatusServiceUnavailable)
		return
	}
	ev.subs[sub.sid] = sub
	ev.mu.Unlock()
	go s.deliver(sub)
	s.writeSubscribed(w, sub.sid, timeout)
	if f, ok := w.(http.Flusher); ok {
		f.Flush() // the initial event must follow the response
	}
	body, err := s.initialEvent(r.Context(), svc)
	if err != nil {
		s.log.Warn().Err(err).Msg("initial event")
		return
	}
	s.enqueue(sub, body)
	s.log.Debug().Str("sid", sub.sid).Str("service", svc.name).Strs("callback", callbacks).Msg("UPnP subscription")
}

func (s *Server) writeSubscribed(w http.ResponseWriter, sid string, timeout time.Duration) {
	h := w.Header()
	h.Set("Date", time.Now().UTC().Format(http.TimeFormat))
	h.Set("Server", s.serverHeader())
	h.Set("Sid", sid)
	h.Set("Timeout", "Second-"+strconv.Itoa(int(timeout.Seconds())))
	h.Set("Content-Length", "0")
	w.WriteHeader(http.StatusOK)
}

// serveUnsubscribe handles UNSUBSCRIBE.
func (s *Server) serveUnsubscribe(w http.ResponseWriter, r *http.Request, svc *service) {
	sid := r.Header.Get("Sid")
	if sid == "" || r.Header.Get("Callback") != "" || r.Header.Get("Nt") != "" {
		http.Error(w, "bad UNSUBSCRIBE", http.StatusBadRequest)
		return
	}
	ev := s.events
	ev.mu.Lock()
	sub, ok := ev.subs[sid]
	if ok && sub.svc == svc {
		delete(ev.subs, sid)
		close(sub.queue)
	}
	ev.mu.Unlock()
	if !ok || sub.svc != svc {
		http.Error(w, "unknown subscription", http.StatusPreconditionFailed)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// parseTimeout reads "Second-N" or "Second-infinite", capped at the maximum.
func parseTimeout(h string) time.Duration {
	n, err := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(h), "Second-"))
	if err != nil || n <= 0 {
		return maxSubscriptionTimeout
	}
	return min(time.Duration(n)*time.Second, maxSubscriptionTimeout)
}

// parseCallbacks reads "<url1><url2>". Only HTTP URLs on the subscriber's own address
// are accepted, so subscriptions cannot direct event messages at other hosts.
func parseCallbacks(h string, remote netip.Addr) []string {
	var out []string
	for _, part := range strings.Split(h, "<") {
		raw, _, ok := strings.Cut(part, ">")
		if !ok {
			continue
		}
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || u.Scheme != "http" {
			continue
		}
		ip, err := netip.ParseAddr(u.Hostname())
		if err != nil || !remote.IsValid() || ip.Unmap() != remote {
			continue
		}
		out = append(out, u.String())
	}
	return out
}

// expire drops subscriptions that were not renewed. The caller holds ev.mu.
func (ev *events) expire(now time.Time) {
	for sid, sub := range ev.subs {
		if now.After(sub.expires) {
			delete(ev.subs, sid)
			close(sub.queue)
		}
	}
}

// enqueue queues an event for a subscriber; if its queue is full the event is
// dropped, since a newer one carries the same, current values.
func (s *Server) enqueue(sub *subscription, body []byte) {
	s.events.mu.Lock()
	defer s.events.mu.Unlock()
	if _, ok := s.events.subs[sub.sid]; !ok {
		return
	}
	select {
	case sub.queue <- body:
	default:
	}
}

// deliver sends a subscriber's events in order until it unsubscribes or expires.
func (s *Server) deliver(sub *subscription) {
	for body := range sub.queue {
		seq := sub.seq
		// SEQ wraps to 1, not 0, after its maximum (section 4.3.2).
		if sub.seq == 1<<32-1 {
			sub.seq = 1
		} else {
			sub.seq++
		}
		for _, cb := range sub.callbacks {
			if err := s.notify1(cb, sub.sid, seq, body); err != nil {
				s.log.Debug().Err(err).Str("sid", sub.sid).Str("callback", cb).Msg("event delivery failed")
				continue
			}
			break
		}
	}
}

func (s *Server) notify1(callback, sid string, seq uint32, body []byte) error {
	ctx, cancel := context.WithTimeout(context.Background(), notifyTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "NOTIFY", callback, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", `text/xml; charset="utf-8"`)
	req.Header.Set("Nt", "upnp:event")
	req.Header.Set("Nts", "upnp:propchange")
	req.Header.Set("Sid", sid)
	req.Header.Set("Seq", strconv.FormatUint(uint64(seq), 10))
	resp, err := s.events.client.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}

// initialEvent holds every evented state variable of the service (section 4.2.1).
func (s *Server) initialEvent(ctx context.Context, svc *service) ([]byte, error) {
	switch svc {
	case cds:
		id, err := store.SystemUpdateID(ctx, s.o.DB.R)
		if err != nil {
			return nil, err
		}
		return propertySet("SystemUpdateID", strconv.FormatInt(id, 10), "ContainerUpdateIDs", ""), nil
	case cm:
		return propertySet("SourceProtocolInfo", sourceProtocolInfo(), "SinkProtocolInfo", "",
			"CurrentConnectionIDs", "0"), nil
	}
	return nil, fmt.Errorf("service %s has no events", svc.name)
}

// propertySet renders an event body from name, value pairs.
func propertySet(kv ...string) []byte {
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="utf-8"?>`)
	b.WriteString(`<e:propertyset xmlns:e="urn:schemas-upnp-org:event-1-0">`)
	for i := 0; i+1 < len(kv); i += 2 {
		fmt.Fprintf(&b, `<e:property><%s>%s</%s></e:property>`, kv[i], textEscape(kv[i+1]), kv[i])
	}
	b.WriteString(`</e:propertyset>`)
	return b.Bytes()
}

// watchUpdates sends SystemUpdateID to ContentDirectory subscribers when it changes
// (after a scan), until ctx is done.
func (s *Server) watchUpdates(ctx context.Context) {
	if id, err := store.SystemUpdateID(ctx, s.o.DB.R); err == nil {
		s.events.mu.Lock()
		s.events.lastUpdate = id
		s.events.mu.Unlock()
	}
	tick := time.NewTicker(updateCheckInterval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			s.closeSubscriptions()
			return
		case <-tick.C:
			s.checkUpdates(ctx)
		}
	}
}

func (s *Server) checkUpdates(ctx context.Context) {
	id, err := store.SystemUpdateID(ctx, s.o.DB.R)
	if err != nil {
		return
	}
	ev := s.events
	ev.mu.Lock()
	ev.expire(time.Now())
	changed := id != ev.lastUpdate
	ev.lastUpdate = id
	var subs []*subscription
	for _, sub := range ev.subs {
		if sub.svc == cds && changed {
			subs = append(subs, sub)
		}
	}
	ev.mu.Unlock()
	if len(subs) == 0 {
		return
	}
	body := propertySet("SystemUpdateID", strconv.FormatInt(id, 10))
	for _, sub := range subs {
		s.enqueue(sub, body)
	}
	s.log.Debug().Int64("update_id", id).Int("subscribers", len(subs)).Msg("library changed; notifying subscribers")
}

func (s *Server) closeSubscriptions() {
	ev := s.events
	ev.mu.Lock()
	for sid, sub := range ev.subs {
		delete(ev.subs, sid)
		close(sub.queue)
	}
	ev.mu.Unlock()
}
