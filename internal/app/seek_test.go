package app

import (
	"strconv"
	"testing"
	"time"

	"github.com/brassy/brassy/internal/mp4seek"
)

func TestMP4Point(t *testing.T) {
	// From the start, a file with its index first is sent as it is; where its audio
	// ends still tells a stream that got there as sent whole.
	if sp := mp4Point(
		mp4seek.Point{End: 1000},
		0,
	); sp.Query != nil || sp.End != 0 || sp.At != 0 ||
		sp.AudioEnd != 1000 {
		t.Errorf("start: %+v", sp)
	}
	// One with its index last, and any seek, get a rebuilt head; the audio's end
	// lets a stream that reached it count as sent whole.
	for _, c := range []struct {
		pt  mp4seek.Point
		pos time.Duration
	}{
		{mp4seek.Point{End: 1000, MoovLast: true}, 0},
		{mp4seek.Point{Sample: 703, At: 59989 * time.Millisecond, End: 1000}, time.Minute},
	} {
		sp := mp4Point(c.pt, c.pos)
		if sp.Query.Get("mp4sample") != strconv.FormatInt(c.pt.Sample, 10) || sp.End != 0 || sp.AudioEnd != 1000 ||
			sp.At != c.pt.At {
			t.Errorf("%+v at %v: %+v", c.pt, c.pos, sp)
		}
	}
}
