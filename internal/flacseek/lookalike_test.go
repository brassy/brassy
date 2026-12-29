package flacseek

import (
	"bytes"
	"encoding/binary"
	"math/rand/v2"
	"testing"
	"time"
)

const (
	fakeBlock = 4096
	fakeRate  = 44100
)

// frameHeader returns a valid header of a fixed-blocksize frame: 4096 samples, 44.1 kHz,
// stereo, 16 bits.
func frameHeader(number int) []byte {
	h := []byte{0xff, 0xf8, 0xc9, 0x18}
	h = append(h, []byte(string(rune(number)))...)
	return append(h, crc8(h))
}

// fakeFLAC returns a FLAC file of n frames, and where each starts. Every frame's audio holds
// a valid frame header with a number from lookalike, as real audio does now and then.
func fakeFLAC(n int, lookalike func(frame int) int) ([]byte, []int64) {
	var info [34]byte
	binary.BigEndian.PutUint16(info[0:], fakeBlock)
	binary.BigEndian.PutUint16(info[2:], fakeBlock)
	binary.BigEndian.PutUint16(info[8:], 1700) // the largest frame, in bytes
	binary.BigEndian.PutUint64(info[10:], fakeRate<<44|1<<41|15<<36|uint64(n*fakeBlock))
	b := append([]byte("fLaC\x80\x00\x00\x22"), info[:]...)
	starts := make([]int64, 0, n)
	rnd := rand.New(rand.NewPCG(1, 2)) // the same noise on every run
	noise := func() []byte {
		p := make([]byte, 800)
		for i := range p {
			p[i] = byte(rnd.Uint32())
		}
		return p
	}
	for i := range n {
		start := len(b)
		starts = append(starts, int64(start))
		b = append(b, frameHeader(i)...)
		b = append(b, noise()...)
		b = append(b, frameHeader(lookalike(i))...)
		b = append(b, noise()...)
		b = binary.BigEndian.AppendUint16(b, crc16(0, b[start:]))
	}
	return b, starts
}

// TestLookalikeHeaders: audio data that happens to be a valid frame header is not a frame.
func TestLookalikeHeaders(t *testing.T) {
	const n = 40
	frameTime := func(i int) time.Duration {
		return time.Duration(float64(i*fakeBlock) / fakeRate * float64(time.Second))
	}
	for name, lookalike := range map[string]func(int) int{
		"far ahead":  func(int) int { return 50000 },
		"far behind": func(int) int { return 1 },
		"next frame": func(i int) int { return i + 1 },
	} {
		data, starts := fakeFLAC(n, lookalike)
		size := int64(len(data))
		for i, start := range starts {
			off, at, err := Offset(bytes.NewReader(data), size, frameTime(i)+10*time.Millisecond)
			if err != nil || off != start || at != frameTime(i) {
				t.Fatalf(
					"%s: Offset in frame %d: %d at %v, %v; want %d at %v",
					name,
					i,
					off,
					at,
					err,
					start,
					frameTime(i),
				)
			}
			cut := start + 1500 // past the lookalike
			off, at, err = FrameBefore(bytes.NewReader(data), size, cut)
			if err != nil || off != start || at != frameTime(i) {
				t.Fatalf(
					"%s: FrameBefore in frame %d: %d at %v, %v; want %d at %v",
					name,
					i,
					off,
					at,
					err,
					start,
					frameTime(i),
				)
			}
		}
	}
}
