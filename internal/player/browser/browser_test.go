package browser

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/brassy/brassy/internal/playback"
)

const url = "http://192.168.1.10:8080/stream/1?s=tok&n=1"

func playing(url string, posMS int64) Status {
	return Status{State: "playing", URL: url, PositionMS: posMS, Volume: 50}
}

func newTestPlayer(t *testing.T) *Player {
	t.Helper()
	p := New("tab1", "", func(Command) error { return nil })
	t.Cleanup(func() { p.Close() })
	return p
}

// blockSender makes the sender wait on a first status, so that later ones stay queued.
func blockSender(t *testing.T, p *Player) {
	t.Helper()
	p.Report(Status{State: "loading"})
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(time.Millisecond) {
		p.mu.Lock()
		n := len(p.queue)
		p.mu.Unlock()
		if n == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the sender did not take the first status")
		}
	}
}

// receive returns the next n statuses and checks that no more follow.
func receive(t *testing.T, p *Player, n int) []playback.PlayerStatus {
	t.Helper()
	var got []playback.PlayerStatus
	for len(got) < n {
		select {
		case st := <-p.Status():
			got = append(got, st)
		case <-time.After(3 * time.Second):
			t.Fatalf("got %d statuses, want %d: %+v", len(got), n, got)
		}
	}
	select {
	case st := <-p.Status():
		t.Fatalf("unexpected status after %d: %+v", n, st)
	case <-time.After(50 * time.Millisecond):
	}
	return got
}

// Far more reports than any buffer holds come in while the session is busy.
func TestEndSurvivesBusySession(t *testing.T) {
	p := newTestPlayer(t)
	blockSender(t, p)
	for i := range int64(1000) {
		p.Report(playing(url, i))
	}
	p.Report(Status{State: "stopped", URL: url, Ended: true})
	p.Report(Status{State: "stopped", URL: url})
	got := receive(t, p, 4)[1:]
	if got[0].State != playback.StatePlaying || got[0].Position != 999*time.Millisecond {
		t.Errorf("last position: %+v", got[0])
	}
	if !got[1].Ended || got[2].Ended {
		t.Errorf("the end must arrive once, in order: %+v", got[1:])
	}
}

func TestReportMerging(t *testing.T) {
	louder := playing(url, 2)
	louder.Volume, louder.Muted = 80, true
	failed := Status{State: "stopped", URL: url, Error: "decode"}
	for _, c := range []struct {
		name    string
		reports []Status
		want    int
	}{
		{"position, volume and mute", []Status{playing(url, 1), louder}, 1},
		{"state", []Status{playing(url, 1), {State: "paused", URL: url}, playing(url, 1)}, 3},
		{"url", []Status{playing(url, 1), playing(url+"0", 1)}, 2},
		{"errors", []Status{{State: "stopped", URL: url}, failed, failed, {State: "stopped", URL: url}}, 4},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := newTestPlayer(t)
			blockSender(t, p)
			for _, s := range c.reports {
				p.Report(s)
			}
			got := receive(t, p, c.want+1)
			last, want := got[len(got)-1], c.reports[len(c.reports)-1]
			if last.Position != time.Duration(want.PositionMS)*time.Millisecond ||
				last.Volume != want.Volume || last.Muted != want.Muted {
				t.Errorf("last status %+v, want %+v", last, want)
			}
		})
	}
}

func TestQueueLimit(t *testing.T) {
	p := newTestPlayer(t)
	blockSender(t, p)
	p.Report(Status{State: "stopped", URL: "end", Ended: true})
	p.Report(Status{State: "stopped", URL: "error", Error: "decode"})
	for i := range maxQueued {
		p.Report(playing(fmt.Sprint(i), 0))
	}
	got := receive(t, p, maxQueued+1)[1:]
	if !got[0].Ended || got[1].Err == nil {
		t.Errorf("the end and the error must stay: %+v", got[:2])
	}
	if got[2].URI != "2" || got[len(got)-1].URI != fmt.Sprint(maxQueued-1) {
		t.Errorf("the oldest others must go: first %q, last %q", got[2].URI, got[len(got)-1].URI)
	}
}

// A tab that reports nothing but ends cannot grow the queue without limit.
func TestQueueLimitOfEnds(t *testing.T) {
	p := newTestPlayer(t)
	blockSender(t, p)
	for i := range maxQueued + 1 {
		p.Report(Status{State: "stopped", URL: fmt.Sprint(i), Ended: true})
	}
	if got := receive(t, p, maxQueued+1)[1:]; got[0].URI != "1" {
		t.Errorf("first kept: %q", got[0].URI)
	}
}

func TestClose(t *testing.T) {
	for _, busy := range []bool{false, true} {
		t.Run(fmt.Sprintf("busy=%v", busy), func(t *testing.T) {
			p := newTestPlayer(t)
			if busy {
				blockSender(t, p)
				p.Report(playing(url, 1))
			}
			p.Close()
			p.Close()
			p.Report(playing(url, 2))
			timeout := time.After(3 * time.Second)
			for open := true; open; {
				select {
				case _, open = <-p.Status():
				case <-timeout:
					t.Fatal("the sender did not stop")
				}
			}
			if err := p.Play(t.Context()); !errors.Is(err, ErrDisconnected) {
				t.Errorf("play on a closed player: %v", err)
			}
		})
	}
}

func TestCommands(t *testing.T) {
	var got []Command
	p := New("tab1", "", func(c Command) error { got = append(got, c); return nil })
	defer p.Close()
	item := playback.StreamItem{URL: url, MIME: "audio/flac", StartAt: 3 * time.Second}
	if err := errors.Join(
		p.Load(t.Context(), item, true), p.Pause(t.Context()), p.Seek(t.Context(), 2*time.Second),
	); err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].Cmd != "load" || got[0].URL != url || !got[0].Autoplay || got[0].PositionMS != 3000 ||
		got[1].Cmd != "pause" || got[2].Cmd != "seek" || got[2].PositionMS != 2000 {
		t.Errorf("commands: %+v", got)
	}
}
