package connectname

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const testID = "0123456789abcdef0123456789abcdef01234567"

// receiverAt is a fake receiver served by handle.
func receiverAt(t *testing.T, handle http.HandlerFunc) receiver {
	t.Helper()
	srv := httptest.NewServer(handle)
	t.Cleanup(srv.Close)
	host, port, err := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	p, _ := strconv.Atoi(port)
	return receiver{addr: net.ParseIP(host), port: p, cpath: "/zc"}
}

// answering is a receiver handler that answers getInfo on /zc with body.
func answering(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/zc" || r.URL.Query().Get("action") != "getInfo" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}
}

// testResolver is a resolver whose browse finds recvs, at a clock the test moves.
type testResolver struct {
	*Resolver
	browses atomic.Int32
	clock   time.Time
	clockMu sync.Mutex
}

func newTestResolver(t *testing.T, recvs ...receiver) *testResolver {
	t.Helper()
	tr := &testResolver{Resolver: New(context.Background()), clock: time.Unix(1_000_000, 0)}
	tr.client.Timeout = 200 * time.Millisecond
	tr.browse = func(context.Context) ([]receiver, error) {
		tr.browses.Add(1)
		return recvs, nil
	}
	tr.now = func() time.Time {
		tr.clockMu.Lock()
		defer tr.clockMu.Unlock()
		return tr.clock
	}
	return tr
}

func (tr *testResolver) advance(d time.Duration) {
	tr.clockMu.Lock()
	tr.clock = tr.clock.Add(d)
	tr.clockMu.Unlock()
}

// resolve asks for id, waits for the lookup it starts, and asks again.
func (tr *testResolver) resolve(id string) string {
	tr.Name(id)
	tr.wg.Wait()
	return tr.Name(id)
}

func TestIDLike(t *testing.T) {
	for name, want := range map[string]bool{
		testID:                    true,
		strings.ToUpper(testID):   true,
		testID[:32]:               true,
		testID[:31]:               false,
		"":                        false,
		"WiiM Pro Plus":           false,
		testID[:39] + "g":         false,
		"Kitchen " + testID[:32]:  false,
		"living room receiver 01": false,
	} {
		if got := IDLike(name); got != want {
			t.Errorf("IDLike(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestNameTaken(t *testing.T) {
	for _, tc := range []struct {
		desc, body, want string
	}{
		{"remoteName wins", `{"deviceID":"` + testID + `","remoteName":"Den","aliases":[{"name":"Alias","isGroup":"false"}]}`, "Den"},
		{"empty remoteName takes the first alias that isn't a group", `{"deviceID":"` + testID + `","remoteName":"","aliases":[{"name":"Group","isGroup":"true"},{"name":"","isGroup":"false"},{"name":"Receiver","isGroup":"false"},{"name":"Other"}]}`, "Receiver"},
		{"a bool isGroup is taken too", `{"deviceID":"` + testID + `","aliases":[{"name":"Group","isGroup":true},{"name":"Receiver","isGroup":false}]}`, "Receiver"},
		{"only group aliases", `{"deviceID":"` + testID + `","remoteName":"","aliases":[{"name":"Group","isGroup":"true"}]}`, testID},
		{"an id-like name falls through to the next", `{"deviceID":"` + testID + `","remoteName":"` + testID + `","aliases":[{"name":"` + strings.ToUpper(testID) + `","isGroup":"false"},{"name":"Receiver","isGroup":"false"}]}`, "Receiver"},
		{"no aliases", `{"deviceID":"` + testID + `","remoteName":""}`, testID},
		{"id matched in either case", `{"deviceID":"` + strings.ToUpper(testID) + `","remoteName":"Den"}`, "Den"},
		{"bad JSON", `{"deviceID":`, testID},
		{"oversized", `{"deviceID":"` + testID + `","remoteName":"Den","pad":"` + strings.Repeat("x", maxInfo) + `"}`, testID},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			tr := newTestResolver(t, receiverAt(t, answering(tc.body)))
			if got := tr.resolve(testID); got != tc.want {
				t.Errorf("name %q, want %q", got, tc.want)
			}
		})
	}
}

func TestUppercaseNameMatches(t *testing.T) {
	tr := newTestResolver(t, receiverAt(t, answering(`{"deviceID":"`+testID+`","remoteName":"Den"}`)))
	if got := tr.resolve(strings.ToUpper(testID)); got != "Den" {
		t.Errorf("name %q, want Den", got)
	}
}

func TestFailingReceiverIsSkipped(t *testing.T) {
	release := make(chan struct{})
	slow := receiverAt(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	t.Cleanup(func() { close(release) })
	down := receiverAt(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	moved := receiverAt(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://192.0.2.1/zc?action=getInfo", http.StatusFound)
	})
	good := receiverAt(t, answering(`{"deviceID":"`+testID+`","remoteName":"Den"}`))
	tr := newTestResolver(t, slow, down, moved, good)
	if got := tr.resolve(testID); got != "Den" {
		t.Errorf("name %q, want Den after the failing receivers", got)
	}
}

func TestNameNotLikeAnIDIsNotLookedUp(t *testing.T) {
	tr := newTestResolver(t)
	for _, name := range []string{"", "Kitchen", "WiiM Pro Plus"} {
		if got := tr.Name(name); got != name {
			t.Errorf("Name(%q) = %q", name, got)
		}
	}
	tr.wg.Wait()
	if n := tr.browses.Load(); n != 0 {
		t.Errorf("%d browses for names that aren't ids, want none", n)
	}
}

func TestLookupAtMostEveryTwoMinutes(t *testing.T) {
	tr := newTestResolver(t)
	tr.resolve(testID)
	tr.advance(minInterval - time.Second)
	tr.resolve(testID)
	if n := tr.browses.Load(); n != 1 {
		t.Fatalf("%d browses within two minutes, want 1", n)
	}
	tr.advance(time.Second)
	tr.resolve(testID)
	if n := tr.browses.Load(); n != 2 {
		t.Errorf("%d browses after two minutes, want 2", n)
	}
}

func TestLookupReplacesWhatItFinds(t *testing.T) {
	const otherID = "fedcba9876543210fedcba9876543210fedcba98"
	body := `{"deviceID":"` + testID + `","remoteName":"Den"}`
	var mu sync.Mutex
	rc := receiverAt(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		b := body
		mu.Unlock()
		answering(b)(w, r)
	})
	tr := newTestResolver(t, rc)
	if got := tr.resolve(testID); got != "Den" {
		t.Fatalf("name %q, want Den", got)
	}
	mu.Lock()
	body = `{"deviceID":"` + testID + `","remoteName":"Study"}`
	mu.Unlock()
	tr.advance(minInterval)
	// An unknown id starts the next lookup, which renames the known one.
	tr.resolve(otherID)
	if got := tr.Name(testID); got != "Study" {
		t.Errorf("name %q after the next lookup, want Study", got)
	}
}

func TestConcurrentRequestsStartOneLookup(t *testing.T) {
	tr := newTestResolver(t)
	release := make(chan struct{})
	inner := tr.browse
	tr.browse = func(ctx context.Context) ([]receiver, error) {
		<-release
		return inner(ctx)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if got := tr.Name(testID); got != testID {
				t.Errorf("name %q while the lookup runs, want the id", got)
			}
		})
	}
	wg.Wait()
	close(release)
	tr.wg.Wait()
	if n := tr.browses.Load(); n != 1 {
		t.Errorf("%d browses, want 1", n)
	}
}

func TestCPath(t *testing.T) {
	for _, tc := range []struct {
		fields []string
		want   string
	}{
		{[]string{"VERSION=1.0", "CPath=/zc"}, "/zc"},
		{[]string{"cpath=/spotify"}, "/spotify"},
		{[]string{"CPath=zc"}, "/zc"},
		{[]string{"CPath="}, "/"},
		{nil, "/"},
	} {
		if got := cpath(tc.fields); got != tc.want {
			t.Errorf("cpath(%q) = %q, want %q", tc.fields, got, tc.want)
		}
	}
}

func TestIDLikeNameIsLookedUpAgain(t *testing.T) {
	body := `{"deviceID":"` + testID + `","remoteName":"` + testID + `"}`
	var mu sync.Mutex
	rc := receiverAt(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		b := body
		mu.Unlock()
		answering(b)(w, r)
	})
	tr := newTestResolver(t, rc)
	tr.resolve(testID)
	mu.Lock()
	body = `{"deviceID":"` + testID + `","remoteName":"Den"}`
	mu.Unlock()
	tr.advance(minInterval)
	if got := tr.resolve(testID); got != "Den" {
		t.Errorf("name %q after the next lookup, want Den", got)
	}
}
