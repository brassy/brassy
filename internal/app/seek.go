package app

import (
	"context"
	"time"

	"github.com/tallica/music-server/internal/flacseek"
	"github.com/tallica/music-server/internal/library"
	"github.com/tallica/music-server/internal/zipfs"
)

// flacSeeker finds the exact frame to start a FLAC stream at, for players that
// seek by restarting the stream at a byte offset.
func flacSeeker(lib *library.Service) func(ctx context.Context, trackID int64, pos time.Duration) (int64, time.Duration, error) {
	return func(ctx context.Context, trackID int64, pos time.Duration) (int64, time.Duration, error) {
		tf, err := lib.TrackFile(ctx, trackID)
		if err != nil {
			return 0, 0, err
		}
		if tf.Codec != "flac" || tf.Container != "flac" {
			return 0, 0, flacseek.ErrNotFLAC
		}
		f, err := zipfs.Open(tf.Path)
		if err != nil {
			return 0, 0, err
		}
		defer f.Close()
		return flacseek.Offset(f, f.Size(), pos)
	}
}

// flacFrameAt finds the FLAC frame a stream cut off at a byte offset ended in, for
// continuing it on a player that kept playing across a restart.
func flacFrameAt(lib *library.Service) func(ctx context.Context, trackID int64, off int64) (int64, time.Duration, error) {
	return func(ctx context.Context, trackID int64, off int64) (int64, time.Duration, error) {
		tf, err := lib.TrackFile(ctx, trackID)
		if err != nil {
			return 0, 0, err
		}
		if tf.Codec != "flac" || tf.Container != "flac" {
			return 0, 0, flacseek.ErrNotFLAC
		}
		f, err := zipfs.Open(tf.Path)
		if err != nil {
			return 0, 0, err
		}
		defer f.Close()
		return flacseek.FrameBefore(f, f.Size(), off)
	}
}
