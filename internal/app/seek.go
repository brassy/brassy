package app

import (
	"context"
	"fmt"
	"time"

	"github.com/tallica/music-server/internal/flacseek"
	"github.com/tallica/music-server/internal/library"
	"github.com/tallica/music-server/internal/oggseek"
	"github.com/tallica/music-server/internal/pcmseek"
	"github.com/tallica/music-server/internal/player/slimproto"
	"github.com/tallica/music-server/internal/zipfs"
)

// seeker finds where to start a stream to play from a position, for players that
// seek by restarting the stream at a byte offset: the exact FLAC frame; the sample
// frame of a WAV or AIFF file together with the samples' format, which the stream
// no longer carries once it starts past the header; or the Ogg Vorbis page, sent
// after the header pages the decoder needs first.
func seeker(lib *library.Service) func(ctx context.Context, trackID int64, pos time.Duration) (slimproto.SeekPoint, error) {
	return func(ctx context.Context, trackID int64, pos time.Duration) (slimproto.SeekPoint, error) {
		tf, err := lib.TrackFile(ctx, trackID)
		if err != nil {
			return slimproto.SeekPoint{}, err
		}
		flac := tf.Codec == "flac" && tf.Container == "flac"
		pcm := tf.Container == "wav" || tf.Container == "aiff"
		vorbis := tf.Codec == "vorbis" && tf.Container == "ogg"
		if !flac && !pcm && !vorbis {
			return slimproto.SeekPoint{}, fmt.Errorf("no exact seek in %s/%s", tf.Container, tf.Codec)
		}
		f, err := zipfs.Open(tf.Path)
		if err != nil {
			return slimproto.SeekPoint{}, err
		}
		defer f.Close()
		if flac {
			off, at, err := flacseek.Offset(f, f.Size(), pos)
			return slimproto.SeekPoint{Offset: off, At: at}, err
		}
		if vorbis {
			pt, err := oggseek.Offset(f, f.Size(), pos)
			return slimproto.SeekPoint{Offset: pt.Offset, At: pt.At, Head: pt.HeaderEnd}, err
		}
		pt, err := pcmseek.Offset(f, f.Size(), pos)
		if err != nil {
			return slimproto.SeekPoint{}, err
		}
		return slimproto.SeekPoint{Offset: pt.Offset, End: pt.End, At: pt.At, PCM: &slimproto.PCMFormat{
			Bits: pt.Format.Bits, Rate: pt.Format.Rate, Channels: pt.Format.Channels, BigEndian: pt.Format.BigEndian,
		}}, nil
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
