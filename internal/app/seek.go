package app

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/brassy/brassy/internal/flacseek"
	"github.com/brassy/brassy/internal/library"
	"github.com/brassy/brassy/internal/mp4seek"
	"github.com/brassy/brassy/internal/oggseek"
	"github.com/brassy/brassy/internal/pcmseek"
	"github.com/brassy/brassy/internal/player/slimproto"
	"github.com/brassy/brassy/internal/zipfs"
)

// seeker finds where to start a stream to play from a position, for players that
// seek by restarting the stream at a byte offset: the exact FLAC frame; the sample
// frame of a WAV or AIFF file together with the samples' format, which the stream
// no longer carries once it starts past the header; the Ogg Vorbis page, sent
// after the header pages the decoder needs first; or the M4A sample, sent after a
// head rebuilt to start there.
func seeker(
	lib *library.Service,
) func(ctx context.Context, trackID int64, pos time.Duration) (slimproto.SeekPoint, error) {
	return func(ctx context.Context, trackID int64, pos time.Duration) (slimproto.SeekPoint, error) {
		tf, err := lib.TrackFile(ctx, trackID)
		if err != nil {
			return slimproto.SeekPoint{}, err
		}
		flac := tf.Codec == "flac" && tf.Container == "flac"
		pcm := tf.Container == "wav" || tf.Container == "aiff"
		vorbis := tf.Codec == "vorbis" && tf.Container == "ogg"
		mp4 := tf.Container == "mp4" && (tf.Codec == "aac" || tf.Codec == "alac")
		if !flac && !pcm && !vorbis && !mp4 {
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
			return slimproto.SeekPoint{At: pt.At, Query: url.Values{
				"head": {strconv.FormatInt(pt.HeaderEnd, 10)}, "from": {strconv.FormatInt(pt.Offset, 10)},
			}}, err
		}
		if mp4 {
			pt, err := mp4seek.Offset(f, f.Size(), pos)
			if err != nil {
				return slimproto.SeekPoint{}, err
			}
			return mp4Point(pt, pos), nil
		}
		pt, err := pcmseek.Offset(f, f.Size(), pos)
		if err != nil {
			return slimproto.SeekPoint{}, err
		}
		return slimproto.SeekPoint{
			Offset:   pt.Offset,
			End:      pt.End,
			AudioEnd: pt.End,
			At:       pt.At,
			PCM: &slimproto.PCMFormat{
				Bits:      pt.Format.Bits,
				Rate:      pt.Format.Rate,
				Channels:  pt.Format.Channels,
				BigEndian: pt.Format.BigEndian,
			},
		}, nil
	}
}

// flacFrameAt finds the FLAC frame a stream cut off at a byte offset ended in, for
// continuing it on a player that kept playing across a restart.
func flacFrameAt(
	lib *library.Service,
) func(ctx context.Context, trackID int64, off int64) (int64, time.Duration, error) {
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

// mp4Point is how to start an M4A stream at pos: the file as it is from the start,
// unless it keeps its index after the audio, else a head rebuilt to start at the
// sample. Either way it says where the audio ends, since a rebuilt stream stops
// there: one that got there was sent whole, for taking over a player after a
// restart.
func mp4Point(pt mp4seek.Point, pos time.Duration) slimproto.SeekPoint {
	if pos <= 0 && !pt.MoovLast {
		return slimproto.SeekPoint{AudioEnd: pt.End}
	}
	return slimproto.SeekPoint{
		At: pt.At, AudioEnd: pt.End,
		Query: url.Values{"mp4sample": {strconv.FormatInt(pt.Sample, 10)}},
	}
}
