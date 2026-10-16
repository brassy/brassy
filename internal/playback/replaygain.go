package playback

import (
	"context"
	"encoding/json"
	"fmt"
	"math"

	"github.com/tallica/music-server/internal/library"
	"github.com/tallica/music-server/internal/store"
)

// ReplayGain modes.
const (
	RGOff   = "off"
	RGTrack = "track"
	RGAlbum = "album"
	// RGAuto uses album gain, or track gain while the queue is shuffled.
	RGAuto = "auto"
)

// rgKey is the kv key the ReplayGain settings are stored under.
const rgKey = "replaygain"

// maxPreamp bounds the preamp, in dB either way.
const maxPreamp = 15

// ReplayGain is how track loudness tags are applied to playback.
type ReplayGain struct {
	Mode string `json:"mode"`
	// Preamp is added to the tagged gain, in dB.
	Preamp float64 `json:"preamp"`
	// PreventClipping lowers the gain so the tagged peak stays at full scale or below.
	PreventClipping bool `json:"preventClipping"`
}

// DefaultReplayGain is used until the settings are changed.
var DefaultReplayGain = ReplayGain{Mode: RGOff, PreventClipping: true}

// Validate checks the mode and preamp.
func (rg ReplayGain) Validate() error {
	switch rg.Mode {
	case RGOff, RGTrack, RGAlbum, RGAuto:
	default:
		return fmt.Errorf("replaygain mode %q: want off, track, album or auto", rg.Mode)
	}
	if math.IsNaN(rg.Preamp) || math.Abs(rg.Preamp) > maxPreamp {
		return fmt.Errorf("replaygain preamp %v dB: want -%d to %d", rg.Preamp, maxPreamp, maxPreamp)
	}
	return nil
}

// Gain is the linear factor to play t at, or 0 for none (the mode is off or the
// track has no ReplayGain tags). shuffled picks track gain in auto mode.
func (rg ReplayGain) Gain(t library.Track, shuffled bool) float64 {
	album := rg.Mode == RGAlbum || (rg.Mode == RGAuto && !shuffled)
	var gain, peak *float64
	switch {
	case rg.Mode == RGOff:
		return 0
	case album && t.RGAlbumGain != nil:
		gain, peak = t.RGAlbumGain, t.RGAlbumPeak
	case t.RGTrackGain != nil:
		gain, peak = t.RGTrackGain, t.RGTrackPeak
	case t.RGAlbumGain != nil:
		gain, peak = t.RGAlbumGain, t.RGAlbumPeak
	default:
		return 0
	}
	f := math.Pow(10, (*gain+rg.Preamp)/20)
	if rg.PreventClipping && peak != nil && *peak > 0 {
		f = math.Min(f, 1 / *peak)
	}
	return f
}

// loadReplayGain reads the stored settings, or the defaults.
func loadReplayGain(ctx context.Context, q store.Querier) (ReplayGain, error) {
	v, err := store.GetKV(ctx, q, rgKey)
	if err != nil || v == "" {
		return DefaultReplayGain, err
	}
	rg := DefaultReplayGain
	if err := json.Unmarshal([]byte(v), &rg); err != nil {
		return DefaultReplayGain, err
	}
	if err := rg.Validate(); err != nil {
		return DefaultReplayGain, err
	}
	return rg, nil
}

// ReplayGain returns the current settings.
func (s *Service) ReplayGain() ReplayGain {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rg
}

// SetReplayGain validates, stores and applies the settings. Tracks already sent
// to a player keep the gain they were sent with.
func (s *Service) SetReplayGain(ctx context.Context, rg ReplayGain) error {
	if err := rg.Validate(); err != nil {
		return err
	}
	b, err := json.Marshal(rg)
	if err != nil {
		return err
	}
	if err := store.SetKV(ctx, s.db.W, rgKey, string(b)); err != nil {
		return err
	}
	s.mu.Lock()
	s.rg = rg
	s.mu.Unlock()
	return nil
}
