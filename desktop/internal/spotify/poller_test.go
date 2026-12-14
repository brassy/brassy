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

	"github.com/brassy/brassy/desktop/internal/soloist"
)

// fakeRemote counts the poller's fetches and answers with what the test sets.
type fakeRemote struct {
	mu                 sync.Mutex
	players, devs, mes int
	playing            bool
	err                error
	// playerErr fails only the playback fetch.
	playerErr error
	// player, when set, is the playback answered, nil included.
	player func() *Player
	// devices, when set, is the device list answered.
	devices []Device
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
	if f.player != nil {
		return f.player(), nil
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
	if f.devices != nil {
		return f.devices, nil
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

	tp.touch(false)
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
		tp.touch(false)
		tp.at(time.Duration(s) * time.Second)
	}
	// Playing: the playback at 0, 2, 4, …, 16 s; the devices at 0 and 15 s.
	tp.want(t, "playing", 9, 2)

	tp = newTestPoller()
	for s := 0; s <= 16; s++ {
		tp.touch(false)
		tp.at(time.Duration(s) * time.Second)
	}
	// Not playing: the playback at 0, 5, 10 and 15 s.
	tp.want(t, "idle", 4, 2)
	if _, _, mes := tp.remote.counts(); mes != 1 {
		t.Errorf("%d account fetches, want 1", mes)
	}
}

func TestBackgroundPollsSlowly(t *testing.T) {
	tp := newTestPoller()
	tp.remote.set(true, nil)
	for s := 0; s <= 31; s++ {
		tp.touch(true)
		tp.at(time.Duration(s) * time.Second)
	}
	// Playing: the playback at 0, 10, 20 and 30 s; the devices at 0 s.
	tp.want(t, "playing", 4, 1)

	tp = newTestPoller()
	for s := 0; s <= 61; s++ {
		tp.touch(true)
		tp.at(time.Duration(s) * time.Second)
	}
	// Not playing: the playback at 0, 30 and 60 s; the devices at 0 and 60 s.
	tp.want(t, "idle", 3, 2)
	if _, _, mes := tp.remote.counts(); mes != 0 {
		t.Errorf("%d account fetches in the background, want none", mes)
	}
	if wait, ok := tp.step(context.Background()); !ok || wait != 29*time.Second {
		t.Errorf("wait %s, %v; want 29s, until the playback at 90 s", wait, ok)
	}
}

func TestBackgroundSettlesFast(t *testing.T) {
	tp := newTestPoller()
	tp.remote.set(true, nil)
	tp.touch(true)
	tp.at(0)
	tp.refresh(tp.current(), "")
	for ms := 0; ms <= 12000; ms += 250 {
		tp.touch(true)
		tp.at(time.Duration(ms) * time.Millisecond)
	}
	// The playback never shows a change: every 0.5 s from 0 to 3.5 s, then at 4 s, which sets the
	// background's playing rate (next at 14 s).
	tp.want(t, "after a command", 1+9, 1)
}

func TestPageAfterBackgroundFetchesAtOnce(t *testing.T) {
	tp := newTestPoller()
	tp.touch(true)
	tp.at(0)
	tp.want(t, "background", 1, 1)
	tp.touch(true)
	tp.at(5 * time.Second)
	tp.want(t, "background, idle", 1, 1)
	// The page opens: the playback, the devices and the account's name at once.
	tp.touch(false)
	tp.at(5 * time.Second)
	tp.want(t, "page opened", 2, 2)
	if _, _, mes := tp.remote.counts(); mes != 1 {
		t.Errorf("%d account fetches, want 1", mes)
	}
	// Within the page's lease, a page request doesn't fetch again.
	tp.touch(false)
	tp.at(6 * time.Second)
	tp.want(t, "page within its lease", 2, 2)
	// The page closes; the background takes over at its own rate.
	for s := 7; s <= 40; s++ {
		tp.touch(true)
		tp.at(time.Duration(s) * time.Second)
	}
	// The playback at 10 s (page rate, set at 5 s) and then 40 s; the devices at 20 s (page
	// rate, set at 5 s), and then not until 80 s.
	tp.want(t, "page closed", 4, 3)
}

func TestBackgroundLeaseRunsOut(t *testing.T) {
	tp := newTestPoller()
	tp.touch(true)
	tp.at(0)
	tp.at(9 * time.Second)
	tp.want(t, "within the lease", 1, 1)
	if _, ok := tp.step(context.Background()); !ok {
		t.Error("step within the lease wants no timer")
	}
	tp.at(10 * time.Second)
	if _, ok := tp.step(context.Background()); ok {
		t.Error("step after the lease wants a timer")
	}
	tp.at(time.Minute)
	tp.want(t, "lease over", 1, 1)
}

func TestBackgroundAfterItsLeaseFetchesAtOnce(t *testing.T) {
	tp := newTestPoller()
	tp.touch(true)
	tp.at(0)
	tp.at(12 * time.Second)
	tp.want(t, "lease over", 1, 1)
	// The background comes back before the idle rate's next poll at 30 s: the playback at once.
	tp.touch(true)
	tp.at(12 * time.Second)
	tp.want(t, "background back", 2, 1)
}

func TestBackgroundRetriesAFailureSlowly(t *testing.T) {
	tp := newTestPoller()
	tp.remote.playerErr = errors.New("connection reset")
	for s := 0; s <= 31; s++ {
		tp.touch(true)
		tp.at(time.Duration(s) * time.Second)
	}
	tp.want(t, "failing", 2, 1)
}

func TestNextStepWaitsForTheEarliestFetch(t *testing.T) {
	tp := newTestPoller()
	tp.remote.set(true, nil)
	tp.touch(false)
	if wait, ok := tp.step(context.Background()); !ok || wait != playingEvery {
		t.Errorf("wait %s, %v; want %s", wait, ok, playingEvery)
	}
}

func TestCommandRefreshesAtOnce(t *testing.T) {
	tp := newTestPoller()
	tp.touch(false)
	tp.at(0)
	tp.at(time.Second)
	tp.want(t, "before the command", 1, 1)
	tp.refresh(tp.current(), "")
	tp.at(time.Second)
	tp.want(t, "after the command", 2, 1)
}

func TestCommandPollsOftenForAMoment(t *testing.T) {
	tp := newTestPoller()
	tp.remote.set(true, nil)
	tp.touch(false)
	tp.at(0)
	tp.refresh(tp.current(), "")
	for ms := 0; ms <= 6000; ms += 250 {
		tp.touch(false)
		tp.at(time.Duration(ms) * time.Millisecond)
	}
	// The playback never shows a change: every 0.5 s from 0 to 3.5 s, then at 4 s, which sets the
	// playing rate (next at 6 s), and at 6 s. The devices aren't fetched again.
	tp.want(t, "after a command", 1+10, 1)
}

func TestCommandStopsPollingOftenOnceItShows(t *testing.T) {
	tp := newTestPoller()
	track := "spotify:track:a"
	tp.remote.player = func() *Player {
		return &Player{Playing: true, Track: &Track{URI: track}}
	}
	tp.touch(false)
	tp.at(0)
	tp.refresh(tp.current(), "")
	tp.at(0)
	tp.at(500 * time.Millisecond)
	tp.want(t, "before it shows", 3, 1)
	track = "spotify:track:b"
	tp.at(time.Second)
	tp.want(t, "it shows", 4, 1)
	for ms := 1250; ms < 3000; ms += 250 {
		tp.touch(false)
		tp.at(time.Duration(ms) * time.Millisecond)
	}
	tp.want(t, "after it showed", 4, 1)
	tp.at(3 * time.Second)
	tp.want(t, "the playing rate", 5, 1)
}

func TestTransferDropsStaleReadings(t *testing.T) {
	tp := newTestPoller()
	vol := 40
	on := func(id string) *Player {
		return &Player{Playing: true, Device: &PlayerDevice{ID: id, Volume: &vol}}
	}
	var answer *Player
	tp.remote.player = func() *Player { return answer }
	answer = on("dev-1")
	tp.touch(false)
	tp.at(0)
	shown := func(when, want string) {
		t.Helper()
		got := ""
		if pl := tp.snapshot(tp.gen).player; pl != nil && pl.Device != nil {
			got = pl.Device.ID
		}
		if got != want {
			t.Errorf("%s: playback on %q, want %q", when, got, want)
		}
	}

	tp.refresh(tp.current(), "dev-2")
	tp.at(0)
	shown("not moved yet", "dev-1")
	answer = nil
	tp.at(500 * time.Millisecond)
	shown("nothing playing for a moment", "dev-1")
	answer = on("dev-2")
	tp.at(time.Second)
	shown("moved", "dev-2")
	// Once it shows, the devices are fetched at once.
	tp.at(time.Second)
	tp.want(t, "moved", 4, 2)

	answer = on("dev-1")
	tp.touch(false)
	tp.at(3 * time.Second)
	shown("stale old device", "dev-2")
	answer = nil
	tp.touch(false)
	tp.at(5 * time.Second)
	shown("stale nothing", "dev-2")
	// After the guard, any reading is taken: the playback may really have moved back.
	answer = on("dev-1")
	tp.touch(false)
	tp.at(8 * time.Second)
	shown("after the guard", "dev-1")
}

func TestTransferKnowsTheDeviceFromBeforeIt(t *testing.T) {
	tp := newTestPoller()
	answer := &Player{Playing: true, Device: &PlayerDevice{ID: "dev-1"}}
	tp.remote.player = func() *Player { return answer }
	tp.touch(false)
	tp.at(0)
	// An earlier command keeps the poller fetching every 0.5 s.
	tp.refresh(tp.current(), "")
	tp.at(0)
	before := tp.current()
	// While the transfer is sent, a poll already sees it on dev-2.
	answer = &Player{Playing: true, Device: &PlayerDevice{ID: "dev-2"}}
	tp.at(500 * time.Millisecond)
	tp.refresh(before, "dev-2")
	tp.at(500 * time.Millisecond)
	answer = &Player{Playing: true, Device: &PlayerDevice{ID: "dev-1"}}
	tp.touch(false)
	tp.at(3 * time.Second)
	if pl := tp.snapshot(tp.gen).player; pl == nil || pl.Device.ID != "dev-2" {
		t.Errorf("playback %+v after a stale reading, want it kept on dev-2", pl)
	}
}

func TestPollsWhenTheTrackShouldEnd(t *testing.T) {
	cases := []struct {
		name string
		pl   *Player
		want time.Duration
	}{
		{"paused", &Player{Track: &Track{DurationMS: 10_000}, PositionMS: 9_000}, idleEvery},
		{
			"far from the end",
			&Player{Playing: true, Track: &Track{DurationMS: 10_000}, PositionMS: 1_000},
			playingEvery,
		},
		{
			"near the end",
			&Player{Playing: true, Track: &Track{DurationMS: 10_000}, PositionMS: 9_000},
			time.Second + trackEndSlack,
		},
		{"past the end", &Player{Playing: true, Track: &Track{DurationMS: 10_000}, PositionMS: 10_500}, playingEvery},
		{"no duration", &Player{Playing: true, Track: &Track{}}, playingEvery},
	}
	now := time.Unix(1_000_000, 0)
	for _, c := range cases {
		if got := nextPlayerPoll(now, c.pl, false, false).Sub(now); got != c.want {
			t.Errorf("%s: next poll in %s, want %s", c.name, got, c.want)
		}
	}
	near := cases[2].pl
	if got := nextPlayerPoll(now, near, true, false).Sub(now); got != settleEvery {
		t.Errorf("settling near the end: next poll in %s, want %s", got, settleEvery)
	}

	// The track-end poll applies in the background too, where 9 s left is within its rate.
	bg := map[string]time.Duration{
		"paused":           bgIdleEvery,
		"far from the end": 9*time.Second + trackEndSlack,
		"near the end":     time.Second + trackEndSlack,
		"past the end":     bgPlayingEvery,
		"no duration":      bgPlayingEvery,
	}
	for _, c := range cases {
		if got := nextPlayerPoll(now, c.pl, false, true).Sub(now); got != bg[c.name] {
			t.Errorf("background, %s: next poll in %s, want %s", c.name, got, bg[c.name])
		}
	}
}

func TestRateLimitHoldsOff(t *testing.T) {
	tp := newTestPoller()
	tp.remote.set(false, &RateLimitError{RetryAfter: 30 * time.Second})
	tp.touch(false)
	tp.at(0)
	// The 429 on the playback stops this step's other fetches.
	tp.want(t, "limited", 1, 0)
	if d := tp.snapshot(tp.gen); d.err() == "" {
		t.Error("no error for the page after a 429")
	}
	tp.remote.set(false, nil)
	for s := 1; s < 30; s++ {
		tp.touch(false)
		tp.refresh(tp.current(), "")
		tp.at(time.Duration(s) * time.Second)
	}
	tp.want(t, "within Retry-After", 1, 0)
	tp.touch(false)
	tp.at(30 * time.Second)
	tp.want(t, "after Retry-After", 2, 1)
	if d := tp.snapshot(tp.gen); d.err() != "" || d.user == nil {
		t.Errorf("after recovering: error %q, user %v", d.err(), d.user)
	}
}

func TestFailedFetchStaysReported(t *testing.T) {
	tp := newTestPoller()
	tp.remote.playerErr = errors.New("connection reset")
	tp.touch(false)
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
	tp.touch(false)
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
			answer(
				http.StatusOK,
				`{"is_playing":true,"device":{"id":"dev-1","name":"`+testDeviceName+`"},"item":{"name":"Song"}}`,
			)(
				w,
				r,
			)
		case "/v1/me/player/devices":
			answer(
				http.StatusOK,
				`{"devices":[{"id":"dev-1","name":"`+testDeviceName+`"},{"id":"dev-2","name":"Kitchen"}]}`,
			)(
				w,
				r,
			)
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
	if st.Player.Track == nil || st.Player.Track.Name != "Song" || st.Account.User != "listener" ||
		st.Account.ID != "listener" {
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
	if r := call(
		t,
		s,
		http.MethodPut,
		"/desktop/spotify/settings",
		`{"soloist":{"mode":"connect","addr":"127.0.0.1:1"}}`,
	); r.status != http.StatusOK {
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
		_ = conn.Write(
			ctx,
			websocket.MessageText,
			[]byte(`{"type":"auth_state","logged_in":true,"device_name":"Kitchen"}`),
		)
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

func TestStateSaysWhenTheDevicesArentFetchedYet(t *testing.T) {
	release := make(chan struct{})
	api := newFakeSpotify(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/me/player":
			w.WriteHeader(http.StatusNoContent)
		case "/v1/me/player/devices":
			<-release
			answer(http.StatusOK, `{"devices":[]}`)(w, r)
		default:
			answer(http.StatusOK, `{"id":"listener"}`)(w, r)
		}
	})
	s, _, _ := newConnectedService(t, validToken(), api)
	r := call(t, s, http.MethodGet, "/desktop/spotify/state", "")
	if !strings.Contains(r.body, `"devices":null`) {
		t.Errorf("state %s before the devices were fetched, want them null", r.body)
	}
	close(release)
	deadline := time.Now().Add(10 * time.Second)
	for {
		r = call(t, s, http.MethodGet, "/desktop/spotify/state", "")
		if strings.Contains(r.body, `"devices":[]`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("state %s, want an empty device list once fetched", r.body)
		}
		time.Sleep(10 * time.Millisecond)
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

func TestSoloistSigningInRefreshesTheDevices(t *testing.T) {
	tp := newTestPoller()
	tp.touch(true)
	tp.at(0)
	tp.want(t, "start", 1, 1)

	// The Soloist reports its name: the devices are due at once, though the background's
	// next poll of them is a minute away.
	tp.touch(true)
	tp.expectDevice("Test Mac")
	tp.at(3 * time.Second)
	tp.want(t, "signed in", 1, 2)
	// Spotify doesn't list it yet: again soon.
	tp.touch(true)
	tp.at(8 * time.Second)
	tp.want(t, "not listed yet", 1, 3)

	tp.remote.mu.Lock()
	tp.remote.devices = []Device{{ID: "dev-1", Name: "Kitchen"}, {ID: "dev-2", Name: "Test Mac"}}
	tp.remote.mu.Unlock()
	tp.touch(true)
	tp.at(13 * time.Second)
	tp.want(t, "listed", 1, 4)
	// Listed: back to the background's rate.
	for s := 14; s <= 60; s++ {
		tp.touch(true)
		tp.at(time.Duration(s) * time.Second)
	}
	tp.want(t, "after it showed", 3, 4)

	// The same name again changes nothing.
	tp.expectDevice("Test Mac")
	tp.touch(true)
	tp.at(61 * time.Second)
	tp.want(t, "same name", 3, 4)
}

func TestSoloistMissingFromTheDevicesStopsTheHurry(t *testing.T) {
	tp := newTestPoller()
	tp.expectDevice("Elsewhere")
	for s := 0; s <= 120; s++ {
		tp.touch(true)
		tp.at(time.Duration(s) * time.Second)
	}
	// Every 5 s for the first minute (0, 5, …, 60 s), then at the background's rate (120 s).
	tp.want(t, "never listed", 5, 14)
}

func TestNewAccountLooksForTheSoloistAgain(t *testing.T) {
	tp := newTestPoller()
	tp.remote.mu.Lock()
	tp.remote.devices = []Device{{ID: "dev-2", Name: "Test Mac"}}
	tp.remote.mu.Unlock()
	tp.expectDevice("Test Mac")
	tp.touch(true)
	tp.at(0)
	tp.want(t, "listed", 1, 1)

	// Minutes later another account connects, which doesn't list the Soloist yet.
	tp.remote.mu.Lock()
	tp.remote.devices = []Device{{ID: "dev-1", Name: "Kitchen"}}
	tp.remote.mu.Unlock()
	tp.gen = 2
	for s := 300; s <= 311; s++ {
		tp.touch(true)
		tp.at(time.Duration(s) * time.Second)
	}
	// The lease ran out long ago, so the first touch counts from 301 s: the devices at 301, 306
	// and 311 s, not only at 301 s.
	tp.want(t, "other account", 2, 4)
}
