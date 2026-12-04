package spotify

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/tallica/music-server/desktop/internal/soloist"
)

// fakeRemote counts the poller's fetches and answers with what the test sets.
type fakeRemote struct {
	mu                 sync.Mutex
	players, devs, mes int
	playing            bool
	err                error
	// playerErr fails only the playback fetch.
	playerErr error
}

func (f *fakeRemote) Player(context.Context) (*Player, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.players++
	if f.err != nil {
		return nil, f.err
	}
	if f.playerErr != nil {
		return nil, f.playerErr
	}
	return &Player{Playing: f.playing}, nil
}

func (f *fakeRemote) Devices(context.Context) ([]Device, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.devs++
	if f.err != nil {
		return nil, f.err
	}
	return []Device{{ID: "dev-1", Name: "Kitchen"}}, nil
}

func (f *fakeRemote) Me(context.Context) (*User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.mes++
	if f.err != nil {
		return nil, f.err
	}
	return &User{Name: "Listener"}, nil
}

func (f *fakeRemote) counts() (players, devs, mes int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.players, f.devs, f.mes
}

func (f *fakeRemote) set(playing bool, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.playing, f.err = playing, err
}

// testPoller is a poller on a fake clock, with its account at generation gen.
type testPoller struct {
	*poller
	remote *fakeRemote
	now    time.Time
	gen    uint64
}

func newTestPoller() *testPoller {
	tp := &testPoller{remote: &fakeRemote{}, now: time.Unix(1_000_000, 0), gen: 1}
	tp.poller = newPoller(func() (remote, uint64, error) { return tp.remote, tp.gen, nil })
	tp.poller.now = func() time.Time { return tp.now }
	return tp
}

// at moves the clock to d after the start and runs one step.
func (tp *testPoller) at(d time.Duration) {
	tp.now = time.Unix(1_000_000, 0).Add(d)
	tp.step(context.Background())
}

func (tp *testPoller) want(t *testing.T, when string, players, devs int) {
	t.Helper()
	p, d, _ := tp.remote.counts()
	if p != players || d != devs {
		t.Errorf("%s: %d player and %d devices fetches, want %d and %d", when, p, d, players, devs)
	}
}

func TestNoPollingWithoutState(t *testing.T) {
	tp := newTestPoller()
	if _, ok := tp.step(context.Background()); ok {
		t.Error("step without a lease wants a timer")
	}
	tp.want(t, "never asked", 0, 0)

	tp.touch()
	tp.at(0)
	tp.want(t, "asked", 1, 1)
	tp.at(9 * time.Second)
	tp.want(t, "within the lease", 2, 1)
	tp.at(10 * time.Second)
	tp.want(t, "lease over", 2, 1)
	tp.at(time.Minute)
	tp.want(t, "long after", 2, 1)
}

func TestPollingRates(t *testing.T) {
	tp := newTestPoller()
	tp.remote.set(true, nil)
	for s := 0; s <= 16; s++ {
		tp.touch()
		tp.at(time.Duration(s) * time.Second)
	}
	// Playing: the playback at 0, 2, 4, …, 16 s; the devices at 0 and 15 s.
	tp.want(t, "playing", 9, 2)

	tp = newTestPoller()
	for s := 0; s <= 16; s++ {
		tp.touch()
		tp.at(time.Duration(s) * time.Second)
	}
	// Not playing: the playback at 0, 5, 10 and 15 s.
	tp.want(t, "idle", 4, 2)
	if _, _, mes := tp.remote.counts(); mes != 1 {
		t.Errorf("%d account fetches, want 1", mes)
	}
}

func TestNextStepWaitsForTheEarliestFetch(t *testing.T) {
	tp := newTestPoller()
	tp.remote.set(true, nil)
	tp.touch()
	if wait, ok := tp.step(context.Background()); !ok || wait != playingEvery {
		t.Errorf("wait %s, %v; want %s", wait, ok, playingEvery)
	}
}

func TestCommandRefreshesAtOnce(t *testing.T) {
	tp := newTestPoller()
	tp.touch()
	tp.at(0)
	tp.at(time.Second)
	tp.want(t, "before the command", 1, 1)
	tp.refresh()
	tp.at(time.Second)
	tp.want(t, "after the command", 2, 2)
}

func TestRateLimitHoldsOff(t *testing.T) {
	tp := newTestPoller()
	tp.remote.set(false, &RateLimitError{RetryAfter: 30 * time.Second})
	tp.touch()
	tp.at(0)
	// The 429 on the playback stops this step's other fetches.
	tp.want(t, "limited", 1, 0)
	if d := tp.snapshot(tp.gen); d.err() == "" {
		t.Error("no error for the page after a 429")
	}
	tp.remote.set(false, nil)
	for s := 1; s < 30; s++ {
		tp.touch()
		tp.refresh()
		tp.at(time.Duration(s) * time.Second)
	}
	tp.want(t, "within Retry-After", 1, 0)
	tp.touch()
	tp.at(30 * time.Second)
	tp.want(t, "after Retry-After", 2, 1)
	if d := tp.snapshot(tp.gen); d.err() != "" || d.user == nil {
		t.Errorf("after recovering: error %q, user %v", d.err(), d.user)
	}
}

func TestFailedFetchStaysReported(t *testing.T) {
	tp := newTestPoller()
	tp.remote.playerErr = errors.New("connection reset")
	tp.touch()
	tp.at(0)
	tp.want(t, "first step", 1, 1)
	d := tp.snapshot(tp.gen)
	if d.err() == "" || len(d.devices) != 1 {
		t.Errorf("error %q, devices %v; want the playback's failure kept beside the devices", d.err(), d.devices)
	}
	// The failed playback is tried again at the slower rate.
	tp.at(4 * time.Second)
	tp.want(t, "before the retry", 1, 1)
	tp.remote.playerErr = nil
	tp.at(5 * time.Second)
	tp.want(t, "retry", 2, 1)
	if d := tp.snapshot(tp.gen); d.err() != "" {
		t.Errorf("error %q after the playback recovered, want none", d.err())
	}
}

func TestNewSignInClearsTheData(t *testing.T) {
	tp := newTestPoller()
	tp.remote.set(true, nil)
	tp.touch()
	tp.at(0)
	if d := tp.snapshot(tp.gen); d.player == nil || len(d.devices) != 1 || d.user == nil {
		t.Fatalf("snapshot %+v, want the fetched data", d)
	}
	tp.gen++
	if d := tp.snapshot(tp.gen); d.player != nil || d.devices != nil || d.user != nil {
		t.Errorf("snapshot for a new sign-in %+v, want nothing", d)
	}
	// The new sign-in is fetched at once, not on the old one's schedule.
	tp.at(time.Second)
	tp.want(t, "new sign-in", 2, 2)
}

func TestStateStartsPolling(t *testing.T) {
	var mu sync.Mutex
	var paths []string
	api := newFakeSpotify(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
		switch r.URL.Path {
		case "/v1/me/player":
			answer(http.StatusOK, `{"is_playing":true,"device":{"id":"dev-1","name":"`+testDeviceName+`"},"item":{"name":"Song"}}`)(w, r)
		case "/v1/me/player/devices":
			answer(http.StatusOK, `{"devices":[{"id":"dev-1","name":"`+testDeviceName+`"},{"id":"dev-2","name":"Kitchen"}]}`)(w, r)
		default:
			answer(http.StatusOK, `{"id":"listener","display_name":null}`)(w, r)
		}
	})
	s, _, _ := newConnectedService(t, validToken(), api)
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	n := len(paths)
	mu.Unlock()
	if n != 0 {
		t.Fatalf("%d Web API requests before the page asked, want none", n)
	}

	deadline := time.Now().Add(10 * time.Second)
	var st stateView
	for {
		decode(t, call(t, s, http.MethodGet, "/desktop/spotify/state", ""), &st)
		if st.Player != nil && len(st.Devices) == 2 && st.Account.User != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("never polled: %+v", st)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if st.Player.Track == nil || st.Player.Track.Name != "Song" || st.Account.User != "listener" {
		t.Errorf("state %+v, player %+v", st.Account, st.Player)
	}
	// Soloist is off, so no device is marked as it, even with its name.
	for _, d := range st.Devices {
		if d.Soloist {
			t.Errorf("device %+v marked as Soloist while it is off", d)
		}
	}
	// A Soloist that isn't connected has only the configured name, which another device may
	// carry, so nothing is marked.
	if r := call(t, s, http.MethodPut, "/desktop/spotify/settings", `{"soloist":{"mode":"connect","addr":"127.0.0.1:1"}}`); r.status != http.StatusOK {
		t.Fatalf("save settings: status %d: %s", r.status, r.body)
	}
	decode(t, call(t, s, http.MethodGet, "/desktop/spotify/state", ""), &st)
	for _, d := range st.Devices {
		if d.Soloist {
			t.Errorf("device %+v marked while Soloist isn't connected", d)
		}
	}

	// A connected Soloist marks the device with the name it reports.
	ws := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		ctx := r.Context()
		_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"auth_state","logged_in":true,"device_name":"Kitchen"}`))
		for {
			if _, _, err := conn.Read(ctx); err != nil {
				return
			}
		}
	}))
	t.Cleanup(ws.Close)
	body := `{"soloist":{"mode":"connect","addr":"` + strings.TrimPrefix(ws.URL, "http://") + `"}}`
	if r := call(t, s, http.MethodPut, "/desktop/spotify/settings", body); r.status != http.StatusOK {
		t.Fatalf("save settings: status %d: %s", r.status, r.body)
	}
	for {
		decode(t, call(t, s, http.MethodGet, "/desktop/spotify/state", ""), &st)
		if st.Soloist.Snapshot != nil && st.Soloist.Snapshot.DeviceName != "" && len(st.Devices) == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("Soloist never connected: %+v", st.Soloist)
		}
		time.Sleep(10 * time.Millisecond)
	}
	for _, d := range st.Devices {
		if d.Soloist != (d.Name == "Kitchen") {
			t.Errorf("device %+v: soloist %v, want only Kitchen", d, d.Soloist)
		}
	}
	r := call(t, s, http.MethodGet, "/desktop/spotify/state", "")
	if strings.Contains(r.body, "access-0") || strings.Contains(r.body, "refresh-0") {
		t.Errorf("state shows the token: %s", r.body)
	}
}

func TestStateWithoutAccountHasNoPlayer(t *testing.T) {
	s, _ := newService(t, Settings{})
	r := call(t, s, http.MethodGet, "/desktop/spotify/state", "")
	if !strings.Contains(r.body, `"player":null`) || !strings.Contains(r.body, `"devices":[]`) {
		t.Errorf("state %s, want no player and no devices", r.body)
	}
}

func TestOnlyAReportedNameMarksTheSoloist(t *testing.T) {
	for _, tc := range []struct {
		name string
		st   soloist.Status
		want string
	}{
		{"not connected", soloist.Status{DeviceName: testDeviceName}, ""},
		{"connected, no name yet", soloist.Status{DeviceName: testDeviceName, Snapshot: &soloist.Snapshot{}}, ""},
		{"reported", soloist.Status{DeviceName: "Kitchen", Snapshot: &soloist.Snapshot{DeviceName: "Kitchen"}}, "Kitchen"},
	} {
		if got := reportedName(tc.st); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}
