package upnpcd

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brassy/brassy/internal/store"
)

// eventSink records event messages delivered to it.
type eventSink struct {
	mu   sync.Mutex
	msgs []eventMsg
	srv  *httptest.Server
}

type eventMsg struct {
	sid, seq, nt, nts, body string
}

func newSink(t *testing.T) *eventSink {
	t.Helper()
	k := &eventSink{}
	k.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		k.mu.Lock()
		k.msgs = append(k.msgs, eventMsg{
			r.Header.Get("Sid"), r.Header.Get("Seq"), r.Header.Get("Nt"),
			r.Header.Get("Nts"), string(b),
		})
		k.mu.Unlock()
	}))
	t.Cleanup(k.srv.Close)
	return k
}

func (k *eventSink) wait(t *testing.T, n int) []eventMsg {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		k.mu.Lock()
		got := append([]eventMsg{}, k.msgs...)
		k.mu.Unlock()
		if len(got) >= n {
			return got
		}
		if time.Now().After(deadline) {
			t.Fatalf("got %d event messages, want %d", len(got), n)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// genaResponse is the status and headers of a SUBSCRIBE or UNSUBSCRIBE response.
type genaResponse struct {
	StatusCode int
	Header     http.Header
}

func (e *env) gena(t *testing.T, method string, svc *service, headers map[string]string) genaResponse {
	t.Helper()
	req, _ := http.NewRequest(method, e.url+svc.eventPath(), nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return genaResponse{resp.StatusCode, resp.Header}
}

func TestSubscribeAndNotify(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	sink := newSink(t)
	resp := e.gena(t, "SUBSCRIBE", cds, map[string]string{
		"Callback": "<" + sink.srv.URL + "/ev>", "Nt": "upnp:event", "Timeout": "Second-7200",
	})
	sid := resp.Header.Get("Sid")
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(sid, "uuid:") {
		t.Fatalf("SUBSCRIBE: HTTP %d, SID %q", resp.StatusCode, sid)
	}
	if got := resp.Header.Get("Timeout"); got != "Second-1800" {
		t.Errorf("TIMEOUT = %q, want it capped at Second-1800", got)
	}
	first := sink.wait(t, 1)[0]
	if first.sid != sid || first.seq != "0" || first.nt != "upnp:event" || first.nts != "upnp:propchange" ||
		!strings.Contains(first.body, "<SystemUpdateID>0</SystemUpdateID>") {
		t.Errorf("initial event = %+v", first)
	}

	// A scan bumps SystemUpdateID; the next check notifies with the next SEQ.
	if _, err := store.BumpSystemUpdateID(ctx, e.db.W); err != nil {
		t.Fatal(err)
	}
	e.s.checkUpdates(ctx)
	e.s.checkUpdates(ctx) // unchanged: no second message
	msgs := sink.wait(t, 2)
	if msgs[1].seq != "1" || !strings.Contains(msgs[1].body, "<SystemUpdateID>1</SystemUpdateID>") {
		t.Errorf("update event = %+v", msgs[1])
	}
	time.Sleep(50 * time.Millisecond)
	if n := len(sink.wait(t, 2)); n != 2 {
		t.Errorf("%d messages after an unchanged check, want 2", n)
	}

	// Renewal keeps the SID; UNSUBSCRIBE ends it.
	if r := e.gena(
		t,
		"SUBSCRIBE",
		cds,
		map[string]string{"Sid": sid, "Timeout": "Second-60"},
	); r.StatusCode != http.StatusOK ||
		r.Header.Get("Sid") != sid ||
		r.Header.Get("Timeout") != "Second-60" {
		t.Errorf("renewal: HTTP %d, SID %q, TIMEOUT %q", r.StatusCode, r.Header.Get("Sid"), r.Header.Get("Timeout"))
	}
	if r := e.gena(t, "UNSUBSCRIBE", cds, map[string]string{"Sid": sid}); r.StatusCode != http.StatusOK {
		t.Errorf("UNSUBSCRIBE: HTTP %d", r.StatusCode)
	}
	if r := e.gena(
		t,
		"UNSUBSCRIBE",
		cds,
		map[string]string{"Sid": sid},
	); r.StatusCode != http.StatusPreconditionFailed {
		t.Errorf("second UNSUBSCRIBE: HTTP %d, want 412", r.StatusCode)
	}
	if _, err := store.BumpSystemUpdateID(ctx, e.db.W); err != nil {
		t.Fatal(err)
	}
	e.s.checkUpdates(ctx)
	time.Sleep(50 * time.Millisecond)
	if n := len(sink.wait(t, 2)); n != 2 {
		t.Errorf("%d messages after unsubscribing, want 2", n)
	}
}

func TestConnectionManagerInitialEvent(t *testing.T) {
	e := newEnv(t)
	sink := newSink(t)
	resp := e.gena(t, "SUBSCRIBE", cm, map[string]string{"Callback": "<" + sink.srv.URL + ">", "Nt": "upnp:event"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("SUBSCRIBE: HTTP %d", resp.StatusCode)
	}
	body := sink.wait(t, 1)[0].body
	for _, want := range []string{
		"<SourceProtocolInfo>http-get:*:audio/flac:", "<SinkProtocolInfo></SinkProtocolInfo>",
		"<CurrentConnectionIDs>0</CurrentConnectionIDs>",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("initial event lacks %q:\n%s", want, body)
		}
	}
}

func TestSubscribeErrors(t *testing.T) {
	e := newEnv(t)
	sink := newSink(t)
	for _, c := range []struct {
		name    string
		svc     *service
		method  string
		headers map[string]string
		want    int
	}{
		{"missing NT", cds, "SUBSCRIBE", map[string]string{"Callback": "<" + sink.srv.URL + ">"}, 412},
		{"no callback", cds, "SUBSCRIBE", map[string]string{"Nt": "upnp:event"}, 412},
		{
			"callback on another host", cds, "SUBSCRIBE",
			map[string]string{"Callback": "<http://192.0.2.7:9000/ev>", "Nt": "upnp:event"},
			412,
		},
		{"SID and NT", cds, "SUBSCRIBE", map[string]string{"Sid": "uuid:x", "Nt": "upnp:event"}, 400},
		{"unknown SID", cds, "SUBSCRIBE", map[string]string{"Sid": "uuid:x"}, 412},
		{"UNSUBSCRIBE without SID", cm, "UNSUBSCRIBE", nil, 400},
	} {
		if r := e.gena(t, c.method, c.svc, c.headers); r.StatusCode != c.want {
			t.Errorf("%s: HTTP %d, want %d", c.name, r.StatusCode, c.want)
		}
	}
	// A subscription to one service cannot be renewed through the other.
	r := e.gena(t, "SUBSCRIBE", cm, map[string]string{"Callback": "<" + sink.srv.URL + ">", "Nt": "upnp:event"})
	if r := e.gena(
		t,
		"SUBSCRIBE",
		cds,
		map[string]string{"Sid": r.Header.Get("Sid")},
	); r.StatusCode != http.StatusPreconditionFailed {
		t.Errorf("cross-service renewal: HTTP %d, want 412", r.StatusCode)
	}
}

func TestParseCallbacks(t *testing.T) {
	remote := mustAddr("192.0.2.30")
	got := parseCallbacks(
		"<http://192.0.2.30:4004/a><ftp://192.0.2.30/x><http://192.0.2.31/b> <http://192.0.2.30/c>",
		remote,
	)
	if strings.Join(got, " ") != "http://192.0.2.30:4004/a http://192.0.2.30/c" {
		t.Errorf("callbacks = %q", got)
	}
	for in, want := range map[string]int{"Second-60": 60, "Second-infinite": 1800, "": 1800, "Second-99999": 1800} {
		if got := int(parseTimeout(in).Seconds()); got != want {
			t.Errorf("parseTimeout(%q) = %d, want %d", in, got, want)
		}
	}
}
