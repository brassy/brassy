package playback

import (
	"context"
	"math"
	"path/filepath"
	"testing"

	"github.com/tallica/music-server/internal/library"
)

func fp(f float64) *float64 { return &f }

func TestReplayGainFactor(t *testing.T) {
	tagged := library.Track{RGTrackGain: fp(-6), RGTrackPeak: fp(0.5), RGAlbumGain: fp(-8), RGAlbumPeak: fp(0.9)}
	db := func(f float64) float64 { return math.Pow(10, f/20) }
	cases := []struct {
		name     string
		rg       ReplayGain
		t        library.Track
		shuffled bool
		want     float64
	}{
		{"off", ReplayGain{Mode: RGOff}, tagged, false, 0},
		{"untagged", ReplayGain{Mode: RGTrack}, library.Track{}, false, 0},
		{"track", ReplayGain{Mode: RGTrack}, tagged, false, db(-6)},
		{"album", ReplayGain{Mode: RGAlbum}, tagged, true, db(-8)},
		{"auto in order", ReplayGain{Mode: RGAuto}, tagged, false, db(-8)},
		{"auto shuffled", ReplayGain{Mode: RGAuto}, tagged, true, db(-6)},
		{"album falls back to track", ReplayGain{Mode: RGAlbum}, library.Track{RGTrackGain: fp(-3)}, false, db(-3)},
		{"track falls back to album", ReplayGain{Mode: RGTrack}, library.Track{RGAlbumGain: fp(-4)}, false, db(-4)},
		{"preamp", ReplayGain{Mode: RGTrack, Preamp: 4}, tagged, false, db(-2)},
		// +10 dB is 3.16; a peak of 0.5 allows 2.
		{"clipping prevented", ReplayGain{Mode: RGTrack, Preamp: 16, PreventClipping: true}, tagged, false, 2},
		{"clipping allowed", ReplayGain{Mode: RGTrack, Preamp: 16}, tagged, false, db(10)},
	}
	for _, c := range cases {
		if got := c.rg.Gain(c.t, c.shuffled); math.Abs(got-c.want) > 1e-9 {
			t.Errorf("%s: gain %v, want %v", c.name, got, c.want)
		}
	}
	for _, bad := range []ReplayGain{{Mode: "loud"}, {Mode: RGTrack, Preamp: 20}, {Mode: RGTrack, Preamp: math.NaN()}} {
		if bad.Validate() == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
}

func TestReplayGainSettingsApplyToStreamItems(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	h := newHarness(t, path, 2)
	if _, err := h.db.W.Exec(`UPDATE track SET rg_track_gain = -6, rg_album_gain = -8 WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if h.svc.ReplayGain() != DefaultReplayGain {
		t.Fatalf("defaults: %+v", h.svc.ReplayGain())
	}
	if err := h.svc.SetReplayGain(ctx, ReplayGain{Mode: "loud"}); err == nil {
		t.Fatal("invalid mode accepted")
	}
	if err := h.svc.SetReplayGain(ctx, ReplayGain{Mode: RGAuto}); err != nil {
		t.Fatal(err)
	}
	s := h.session(newFake("uuid:fake", true))
	if err := s.Enqueue(ctx, h.ids, ModeReplace, false, 0); err != nil {
		t.Fatal(err)
	}
	gain := func(shuffle bool) (g1, g2 float64) {
		t.Helper()
		err := s.do(ctx, func() error {
			s.shuffle = shuffle
			for i, g := range []*float64{&g1, &g2} {
				pos := i
				for j, it := range s.queue {
					if it.TrackID == int64(i+1) {
						pos = j
					}
				}
				it, err := s.item(pos)
				if err != nil {
					return err
				}
				*g = it.Gain
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return g1, g2
	}
	if g1, g2 := gain(false); math.Abs(g1-math.Pow(10, -8.0/20)) > 1e-9 || g2 != 0 {
		t.Errorf("auto, in order: %v %v", g1, g2)
	}
	if g1, _ := gain(true); math.Abs(g1-math.Pow(10, -6.0/20)) > 1e-9 {
		t.Errorf("auto, shuffled: %v", g1)
	}
	h.stop()

	// The settings are kept across a restart.
	h = newHarness(t, path, 2)
	defer h.stop()
	if got := h.svc.ReplayGain(); got.Mode != RGAuto {
		t.Errorf("after restart: %+v", got)
	}
}
