package spotify

import (
	"net/http"
	"sync"
	"testing"
	"time"
)

// setPrivateClock makes the private API's cache read the time from the returned pointer.
func setPrivateClock(s *Service) *time.Time {
	now := time.Now()
	s.privateCache.now = func() time.Time { return now }
	return &now
}

func TestPrivateAnswersAreKept(t *testing.T) {
	api := newFakeSpotify(t, refusedPlaylist(answer(http.StatusOK, privatePage(1, privateItem("1")))))
	s := newPrivateService(t, true, api)
	now := setPrivateClock(s)
	ask := func(want int) {
		t.Helper()
		if got := getMix(t, s); len(got.Tracks) != 1 {
			t.Errorf("got %+v, want a track", got)
		}
		if n := len(privateCalls(api)); n != want {
			t.Errorf("%d private calls, want %d", n, want)
		}
	}
	ask(1)
	*now = now.Add(privateAnswerTTL - time.Second)
	ask(1)
	*now = now.Add(2 * time.Second)
	ask(2)

	// Another sign-in may be another account's.
	s.mu.Lock()
	s.privateGen++
	s.mu.Unlock()
	ask(3)
}

func TestPrivateFailuresAreKept(t *testing.T) {
	api := newFakeSpotify(t, refusedPlaylist(answer(http.StatusForbidden, ``)))
	s := newPrivateService(t, true, api)
	now := setPrivateClock(s)
	for i, step := range []struct {
		wait time.Duration
		want int
	}{{0, 1}, {privateErrorTTL - time.Second, 1}, {2 * time.Second, 2}} {
		*now = now.Add(step.wait)
		if got := getMadeForYou(t, s); got.Unavailable != privateRefused {
			t.Errorf("step %d: got %+v, want refused", i, got)
		}
		if n := len(privateCalls(api)); n != step.want {
			t.Errorf("step %d: %d private calls, want %d", i, n, step.want)
		}
	}
}

func TestPrivateRateLimitHoldsEveryQuery(t *testing.T) {
	api := newFakeSpotify(t, refusedPlaylist(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "600")
		answer(http.StatusTooManyRequests, ``)(w, r)
	}))
	s := newPrivateService(t, true, api)
	now := setPrivateClock(s)
	for i, step := range []struct {
		wait time.Duration
		want int
	}{{0, 1}, {599 * time.Second, 1}, {2 * time.Second, 2}} {
		*now = now.Add(step.wait)
		getMix(t, s)
		getMadeForYou(t, s)
		if n := len(privateCalls(api)); n != step.want {
			t.Errorf("step %d: %d private calls, want %d", i, n, step.want)
		}
	}
}

func TestPrivateRequestsAtOnceSendOne(t *testing.T) {
	api := newFakeSpotify(t, refusedPlaylist(answer(http.StatusOK, privatePage(1, privateItem("1")))))
	s := newPrivateService(t, true, api)
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() { s.fillPrivatePlaylist(t.Context(), &PlayingContext{URI: mixURI}) })
	}
	wg.Wait()
	if n := len(privateCalls(api)); n != 1 {
		t.Errorf("%d private calls, want 1", n)
	}
}

func TestPrivatePlaylistShortPages(t *testing.T) {
	api := newFakeSpotify(t, refusedPlaylist(answer(http.StatusOK, privatePage(400, privateItem("1")))))
	got := getMix(t, newPrivateService(t, true, api))
	if n := len(privateCalls(api)); n != maxPlaylistPages || len(got.Tracks) != maxPlaylistPages {
		t.Errorf("%d private calls and %d tracks, want %d of each", n, len(got.Tracks), maxPlaylistPages)
	}
}
