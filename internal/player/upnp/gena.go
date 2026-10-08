package upnp

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// EventPath is the callback path prefix for GENA notifications:
// /upnp/event/{deviceUDN}/{service}.
const EventPath = "/upnp/event/"

// subscriptionTimeout is the requested GENA subscription duration.
const subscriptionTimeout = 300 * time.Second

// subscription is one GENA subscription to a renderer service.
type subscription struct {
	service  string // "AVTransport" | "RenderingControl"
	eventURL string
	callback string
	sid      string
	expires  time.Time
}

// subscribe sends SUBSCRIBE (or a renewal when s.sid is set) per UDA 1.1, section 4.1.
func (s *subscription) subscribe(ctx context.Context, client *http.Client) error {
	req, err := http.NewRequestWithContext(ctx, "SUBSCRIBE", s.eventURL, nil)
	if err != nil {
		return err
	}
	if s.sid != "" {
		req.Header.Set("SID", s.sid)
	} else {
		req.Header.Set("CALLBACK", "<"+s.callback+">")
		req.Header.Set("NT", "upnp:event")
	}
	req.Header.Set("TIMEOUT", fmt.Sprintf("Second-%d", int(subscriptionTimeout.Seconds())))
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		s.sid = ""
		return fmt.Errorf("SUBSCRIBE %s: HTTP %d", s.service, resp.StatusCode)
	}
	if sid := resp.Header.Get("SID"); sid != "" {
		s.sid = sid
	}
	if s.sid == "" {
		return fmt.Errorf("SUBSCRIBE %s: no SID in response", s.service)
	}
	timeout := subscriptionTimeout
	if t := resp.Header.Get("TIMEOUT"); strings.HasPrefix(strings.ToLower(t), "second-") {
		if n, err := strconv.Atoi(t[len("second-"):]); err == nil && n > 0 {
			timeout = time.Duration(n) * time.Second
		}
	}
	s.expires = time.Now().Add(timeout)
	return nil
}

// renewAt is when the subscription should be renewed: at 80% of its lifetime.
func (s *subscription) renewAt() time.Time {
	life := time.Until(s.expires)
	return time.Now().Add(life * 8 / 10)
}

func (s *subscription) unsubscribe(ctx context.Context, client *http.Client) {
	if s.sid == "" {
		return
	}
	req, err := http.NewRequestWithContext(ctx, "UNSUBSCRIBE", s.eventURL, nil)
	if err != nil {
		return
	}
	req.Header.Set("SID", s.sid)
	if resp, err := client.Do(req); err == nil {
		resp.Body.Close()
	}
	s.sid = ""
}

// eventHub routes NOTIFY requests to the renderer that owns the subscription.
type eventHub struct {
	mu        sync.RWMutex
	receivers map[string]func(service string, props map[string]string) // keyed by UDN
}

func newEventHub() *eventHub {
	return &eventHub{receivers: map[string]func(string, map[string]string){}}
}

func (h *eventHub) register(udn string, fn func(string, map[string]string)) {
	h.mu.Lock()
	h.receivers[udn] = fn
	h.mu.Unlock()
}

func (h *eventHub) unregister(udn string) {
	h.mu.Lock()
	delete(h.receivers, udn)
	h.mu.Unlock()
}

// ServeHTTP handles NOTIFY /upnp/event/{udn}/{service}.
func (h *eventHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != "NOTIFY" {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	udn, service := r.PathValue("udn"), r.PathValue("service")
	h.mu.RLock()
	fn := h.receivers[udn]
	h.mu.RUnlock()
	if fn == nil {
		// Unknown subscription: 412 tells the device to stop sending (UDA 1.1, 4.2.2).
		http.Error(w, "unknown subscription", http.StatusPreconditionFailed)
		return
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	props, err := parsePropertySet(data)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	fn(service, props)
	w.WriteHeader(http.StatusOK)
}

// parsePropertySet decodes <e:propertyset><e:property><Name>value</Name>... into a map.
func parsePropertySet(data []byte) (map[string]string, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	props := map[string]string{}
	var path []string
	var text strings.Builder
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return props, nil
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			path = append(path, t.Name.Local)
			text.Reset()
		case xml.CharData:
			text.Write(t)
		case xml.EndElement:
			if len(path) == 3 && path[1] == "property" {
				props[path[2]] = text.String()
			}
			path = path[:len(path)-1]
		}
	}
}

// parseLastChange decodes the LastChange event XML (AVTransport:1 section 2.3.1,
// RenderingControl:1 section 2.3.1) for InstanceID 0 into name -> val.
// Per-channel variables are keyed "Name/Channel" (e.g. "Volume/Master").
func parseLastChange(s string) map[string]string {
	out := map[string]string{}
	dec := xml.NewDecoder(strings.NewReader(s))
	inInstance := false
	for {
		tok, err := dec.Token()
		if err != nil {
			return out
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == "InstanceID" {
				inInstance = attr(t, "val") == "0" || attr(t, "val") == ""
				continue
			}
			if !inInstance || t.Name.Local == "Event" {
				continue
			}
			name := t.Name.Local
			if ch := attr(t, "channel"); ch != "" {
				name += "/" + ch
			}
			out[name] = attr(t, "val")
		case xml.EndElement:
			if t.Name.Local == "InstanceID" {
				inInstance = false
			}
		}
	}
}

func attr(se xml.StartElement, name string) string {
	for _, a := range se.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}
