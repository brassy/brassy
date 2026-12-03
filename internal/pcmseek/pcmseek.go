// Package pcmseek finds the byte offset of the sample frame that plays at a given
// time in an uncompressed WAV or AIFF file, so a player can be started there with
// an HTTP Range request.
//
// A stream started past the header carries no description of its samples, so
// Offset also returns their format, for the player to be told out of band.
package pcmseek

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"time"
)

// ErrNotPCM is returned for files that are not WAV or AIFF.
var ErrNotPCM = errors.New("pcmseek: not a WAV or AIFF file")

// ErrUnsupported is returned for WAV or AIFF files whose samples a raw PCM stream
// cannot describe: floating point, compressed, unsigned 8-bit, or odd sizes.
var ErrUnsupported = errors.New("pcmseek: sample format not supported")

// Format describes the raw samples in a file's sound data.
type Format struct {
	Bits      int // 8, 16, 24 or 32
	Rate      int
	Channels  int
	BigEndian bool
}

// Point is where to start a stream to play from a position.
type Point struct {
	Offset int64         // byte offset of the frame
	End    int64         // where the sound data ends: chunks such as tags may follow
	At     time.Duration // the time that frame plays at
	Format Format
}

// Offset returns the byte offset of the sample frame at pos, the time it plays at
// and the samples' format. r reads the whole file; size is its length.
func Offset(r io.ReadSeeker, size int64, pos time.Duration) (Point, error) {
	head, err := readAt(r, 0, 12)
	if err != nil {
		return Point{}, err
	}
	var d data
	switch {
	case string(head[:4]) == "RIFF" && string(head[8:12]) == "WAVE":
		d, err = readWAV(r, size)
	case string(head[:4]) == "FORM" && (string(head[8:12]) == "AIFF" || string(head[8:12]) == "AIFC"):
		d, err = readAIFF(r, size, string(head[8:12]) == "AIFC")
	default:
		return Point{}, ErrNotPCM
	}
	if err != nil {
		return Point{}, err
	}
	f := d.format
	switch f.Bits {
	case 8, 16, 24, 32:
	default:
		return Point{}, fmt.Errorf("%w: %d-bit samples", ErrUnsupported, f.Bits)
	}
	if f.Rate <= 0 || f.Channels <= 0 {
		return Point{}, fmt.Errorf("pcmseek: bad format: %d Hz, %d channels", f.Rate, f.Channels)
	}
	frame := int64(f.Channels * f.Bits / 8)
	frames := max(0, d.end-d.start) / frame
	if d.frames > 0 {
		frames = min(frames, d.frames)
	}
	if frames == 0 {
		return Point{}, errors.New("pcmseek: no sound data")
	}
	n := int64(0)
	if pos > 0 {
		n = int64(pos.Seconds() * float64(f.Rate))
	}
	n = min(n, frames-1)
	at := time.Duration(float64(n) / float64(f.Rate) * float64(time.Second))
	return Point{Offset: d.start + n*frame, End: d.start + frames*frame, At: at, Format: f}, nil
}

// data is where a file's sound data lies and what it holds.
type data struct {
	start, end int64
	frames     int64 // the frame count the header states, or 0 when it states none
	format     Format
}

func readWAV(r io.ReadSeeker, size int64) (data, error) {
	var d data
	haveFmt := false
	for off := int64(12); off+8 <= size; {
		hdr, err := readAt(r, off, 8)
		if err != nil {
			return d, err
		}
		n := int64(binary.LittleEndian.Uint32(hdr[4:]))
		body := off + 8
		switch string(hdr[:4]) {
		case "fmt ":
			b, err := readAt(r, body, int(min(n, 40)))
			if err != nil || len(b) < 16 {
				return d, errors.New("pcmseek: short WAV fmt chunk")
			}
			tag := binary.LittleEndian.Uint16(b[0:])
			ch := int(binary.LittleEndian.Uint16(b[2:]))
			align := int(binary.LittleEndian.Uint16(b[12:]))
			bits := int(binary.LittleEndian.Uint16(b[14:]))
			if tag == 0xfffe && len(b) >= 26 { // WAVE_FORMAT_EXTENSIBLE: the sub-format GUID starts with the tag
				tag = binary.LittleEndian.Uint16(b[24:])
			}
			if tag != 1 {
				return d, fmt.Errorf("%w: WAV format tag %#x", ErrUnsupported, tag)
			}
			if bits == 8 {
				return d, fmt.Errorf("%w: unsigned 8-bit WAV", ErrUnsupported)
			}
			if ch <= 0 || align != ch*bits/8 {
				return d, fmt.Errorf("%w: %d channels of %d bits in %d-byte frames", ErrUnsupported, ch, bits, align)
			}
			d.format = Format{Bits: bits, Rate: int(binary.LittleEndian.Uint32(b[4:])), Channels: ch}
			haveFmt = true
		case "data":
			if !haveFmt {
				return d, errors.New("pcmseek: WAV data before fmt")
			}
			d.start, d.end = body, body+n
			if d.end > size || n == 0 { // streaming writers leave the size unset
				d.end = size
			}
			return d, nil
		}
		off = body + n + n%2
	}
	return d, errors.New("pcmseek: WAV without a data chunk")
}

func readAIFF(r io.ReadSeeker, size int64, aifc bool) (data, error) {
	var d data
	haveComm := false
	for off := int64(12); off+8 <= size; {
		hdr, err := readAt(r, off, 8)
		if err != nil {
			return d, err
		}
		n := int64(binary.BigEndian.Uint32(hdr[4:]))
		body := off + 8
		switch string(hdr[:4]) {
		case "COMM":
			b, err := readAt(r, body, int(min(n, 22)))
			if err != nil || len(b) < 18 {
				return d, errors.New("pcmseek: short AIFF COMM chunk")
			}
			bits := int(binary.BigEndian.Uint16(b[6:]))
			d.frames = int64(binary.BigEndian.Uint32(b[2:]))
			d.format = Format{
				Bits:      (bits + 7) / 8 * 8, // sizes that are not whole bytes are stored padded
				Rate:      int(math.Round(extended80(b[8:18]))),
				Channels:  int(binary.BigEndian.Uint16(b[0:])),
				BigEndian: true,
			}
			if aifc && len(b) >= 22 {
				switch comp := string(b[18:22]); comp {
				case "NONE", "twos", "in24", "in32":
				case "sowt":
					d.format.BigEndian = false
				default:
					return d, fmt.Errorf("%w: AIFF-C compression %q", ErrUnsupported, comp)
				}
			}
			haveComm = true
		case "SSND":
			if !haveComm {
				return d, errors.New("pcmseek: AIFF SSND before COMM")
			}
			b, err := readAt(r, body, 8)
			if err != nil {
				return d, err
			}
			d.start = body + 8 + int64(binary.BigEndian.Uint32(b))
			d.end = body + n
			if n < 8 || d.end > size { // streaming writers leave the size unset
				d.end = size
			}
			return d, nil
		}
		off = body + n + n%2
	}
	return d, errors.New("pcmseek: AIFF without an SSND chunk")
}

func readAt(r io.ReadSeeker, off int64, n int) ([]byte, error) {
	if _, err := r.Seek(off, io.SeekStart); err != nil {
		return nil, err
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		return nil, err
	}
	return b, nil
}

// extended80 decodes the 80-bit IEEE 754 extended float AIFF stores the rate in.
func extended80(b []byte) float64 {
	exp := int(binary.BigEndian.Uint16(b[0:]) & 0x7fff)
	mant := binary.BigEndian.Uint64(b[2:])
	if exp == 0 && mant == 0 {
		return 0
	}
	v := math.Ldexp(float64(mant), exp-16383-63)
	if b[0]&0x80 != 0 {
		v = -v
	}
	return v
}
