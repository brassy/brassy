// Package flacseek finds the byte offset of the FLAC frame that plays at a given
// time, so a player can be started there with an HTTP Range request.
//
// Every FLAC frame header carries the number of its first sample (or its frame
// number, for fixed-size blocks), so a binary search over the file finds the frame,
// without needing a seek table. The format is described in the FLAC specification
// (RFC 9639).
package flacseek

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"time"
)

// ErrNotFLAC is returned for files that are not native FLAC.
var ErrNotFLAC = errors.New("flacseek: not a FLAC file")

// Offset returns the byte offset of the frame that contains the sample at pos, and
// the time that frame starts at. r reads the whole file; size is its length.
func Offset(r io.ReadSeeker, size int64, pos time.Duration) (int64, time.Duration, error) {
	info, audioStart, err := readHeader(r)
	if err != nil {
		return 0, 0, err
	}
	if pos <= 0 {
		return audioStart, 0, nil
	}
	target := uint64(pos.Seconds() * float64(info.sampleRate))
	if info.totalSamples > 0 && target >= info.totalSamples {
		target = info.totalSamples - 1
	}
	// Binary search for the last frame starting at or before target.
	lo, loSample := audioStart, uint64(0)
	hi := size
	for hi-lo > 64 {
		mid := lo + (hi-lo)/2
		off, sample, err := nextFrame(r, info, mid, hi)
		if err != nil || off >= hi {
			hi = mid
			continue
		}
		if sample <= target {
			lo, loSample = off, sample
		} else {
			hi = mid
		}
	}
	return lo, time.Duration(float64(loSample) / float64(info.sampleRate) * float64(time.Second)), nil
}

type streamInfo struct {
	minBlock, maxBlock uint16
	maxFrame           int64 // bytes; 0 when unknown
	sampleRate         uint32
	bitsPerSample      uint8
	totalSamples       uint64
}

// readHeader reads the "fLaC" marker and metadata blocks, and returns STREAMINFO and
// where the first frame starts.
func readHeader(r io.ReadSeeker) (streamInfo, int64, error) {
	var si streamInfo
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return si, 0, err
	}
	var magic [4]byte
	if _, err := io.ReadFull(r, magic[:]); err != nil || string(magic[:]) != "fLaC" {
		return si, 0, ErrNotFLAC
	}
	off := int64(4)
	for {
		var h [4]byte
		if _, err := io.ReadFull(r, h[:]); err != nil {
			return si, 0, fmt.Errorf("flacseek: metadata: %w", err)
		}
		last, typ := h[0]&0x80 != 0, h[0]&0x7f
		n := int64(h[1])<<16 | int64(h[2])<<8 | int64(h[3])
		off += 4
		if typ == 0 {
			if n < 34 {
				return si, 0, errors.New("flacseek: short STREAMINFO")
			}
			var b [34]byte
			if _, err := io.ReadFull(r, b[:]); err != nil {
				return si, 0, err
			}
			si.minBlock = binary.BigEndian.Uint16(b[0:2])
			si.maxBlock = binary.BigEndian.Uint16(b[2:4])
			si.maxFrame = int64(b[7])<<16 | int64(b[8])<<8 | int64(b[9])
			// 20 bits sample rate, 3 bits channels-1, 5 bits bits-per-sample-1, 36 bits total samples.
			v := binary.BigEndian.Uint64(b[10:18])
			si.sampleRate = uint32(v >> 44)
			si.bitsPerSample = uint8((v>>36)&0x1f) + 1
			si.totalSamples = v & (1<<36 - 1)
			if _, err := r.Seek(n-34, io.SeekCurrent); err != nil {
				return si, 0, err
			}
		} else if _, err := r.Seek(n, io.SeekCurrent); err != nil {
			return si, 0, err
		}
		off += n
		if last {
			break
		}
	}
	if si.sampleRate == 0 {
		return si, 0, errors.New("flacseek: no STREAMINFO")
	}
	return si, off, nil
}

// scanWindow is how far past an offset a frame header is looked for; frames are
// rarely larger than a few tens of kilobytes.
const scanWindow = 256 << 10

// minLookahead is the least read past a frame header to find the frame's end, in case
// STREAMINFO understates the largest frame.
const minLookahead = 64 << 10

// nextFrame finds the first frame at or after from (and before limit), and returns its
// offset and first sample.
func nextFrame(r io.ReadSeeker, si streamInfo, from, limit int64) (int64, uint64, error) {
	if _, err := r.Seek(from, io.SeekStart); err != nil {
		return 0, 0, err
	}
	n := min(int64(scanWindow), limit-from+16)
	lookahead := max(si.maxFrame, minLookahead)
	if si.maxFrame == 0 {
		lookahead = scanWindow
	}
	buf := make([]byte, n+lookahead+maxHeader)
	got, err := io.ReadFull(r, buf)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return 0, 0, err
	}
	atEOF := got < len(buf)
	buf = buf[:got]
	for i := 0; i < min(int(n), len(buf)); {
		j := bytes.IndexByte(buf[i:min(int(n), len(buf))], 0xff)
		if j < 0 {
			break
		}
		i += j
		if sample, ok := parseFrameHeader(buf[i:], si); ok && frameEnds(buf[i:], si, sample, atEOF) {
			return from + int64(i), sample, nil
		}
		i++
	}
	return 0, 0, errors.New("flacseek: no frame found")
}

// maxHeader is the longest frame header, with its CRC.
const maxHeader = 16

// frameEnds reports whether the frame with the valid header at the start of b, whose first
// sample is sample, ends in b: where its CRC-16 matches, and the frame with the next sample
// or the end of the file follows. The header's CRC-8 alone lets through one in 256
// lookalikes in the audio.
func frameEnds(b []byte, si streamInfo, sample uint64, atEOF bool) bool {
	var c uint16
	for i, x := range b {
		c = c<<8 ^ crc16Table[byte(c>>8)^x]
		if c != 0 || i < 6 {
			continue
		}
		if i+1 == len(b) {
			return atEOF
		}
		if next, ok := parseFrameHeader(b[i+1:], si); ok && next == sample+blockSize(b) {
			return true
		}
	}
	return false
}

// blockSize returns the number of samples in the frame with the valid header at the start
// of b.
func blockSize(b []byte) uint64 {
	code := b[2] >> 4
	_, n, _ := decodeUTF8(b[4:])
	switch {
	case code == 1:
		return 192
	case code <= 5:
		return 576 << (code - 2)
	case code == 6:
		return uint64(b[4+n]) + 1
	case code == 7:
		return uint64(binary.BigEndian.Uint16(b[4+n:])) + 1
	default:
		return 256 << (code - 8)
	}
}

// parseFrameHeader checks a frame header (sync code, reserved bits, field codes and
// CRC-8) and returns the frame's first sample.
func parseFrameHeader(b []byte, si streamInfo) (uint64, bool) {
	if len(b) < 6 || b[0] != 0xff || b[1]&0xfe != 0xf8 {
		return 0, false
	}
	variable := b[1]&1 == 1
	bsCode, srCode := b[2]>>4, b[2]&0x0f
	chCode, ssCode := b[3]>>4, (b[3]>>1)&0x07
	if bsCode == 0 || srCode == 0x0f || chCode > 10 || ssCode == 3 || b[3]&1 != 0 {
		return 0, false
	}
	// The coded frame or sample number, UTF-8 style (up to 7 bytes).
	num, n, ok := decodeUTF8(b[4:])
	if !ok {
		return 0, false
	}
	i := 4 + n
	switch bsCode {
	case 6:
		i++
	case 7:
		i += 2
	}
	switch srCode {
	case 12:
		i++
	case 13, 14:
		i += 2
	}
	if i >= len(b) || crc8(b[:i]) != b[i] {
		return 0, false
	}
	if variable {
		return num, true
	}
	if si.minBlock != si.maxBlock || si.minBlock == 0 {
		// Fixed-size blocks should all be the same size; without that the frame
		// number cannot be turned into a sample.
		return 0, false
	}
	return num * uint64(si.minBlock), true
}

// decodeUTF8 decodes FLAC's UTF-8-like coded number.
func decodeUTF8(b []byte) (uint64, int, bool) {
	if len(b) == 0 {
		return 0, 0, false
	}
	c := b[0]
	var v uint64
	var n int
	switch {
	case c&0x80 == 0:
		return uint64(c), 1, true
	case c&0xe0 == 0xc0:
		v, n = uint64(c&0x1f), 2
	case c&0xf0 == 0xe0:
		v, n = uint64(c&0x0f), 3
	case c&0xf8 == 0xf0:
		v, n = uint64(c&0x07), 4
	case c&0xfc == 0xf8:
		v, n = uint64(c&0x03), 5
	case c&0xfe == 0xfc:
		v, n = uint64(c&0x01), 6
	case c == 0xfe:
		v, n = 0, 7
	default:
		return 0, 0, false
	}
	if len(b) < n {
		return 0, 0, false
	}
	for k := 1; k < n; k++ {
		if b[k]&0xc0 != 0x80 {
			return 0, 0, false
		}
		v = v<<6 | uint64(b[k]&0x3f)
	}
	return v, n, true
}

// crc8 is the frame header CRC: polynomial x^8 + x^2 + x + 1, initial value 0.
func crc8(b []byte) byte {
	var c byte
	for _, x := range b {
		c ^= x
		for range 8 {
			if c&0x80 != 0 {
				c = c<<1 ^ 0x07
			} else {
				c <<= 1
			}
		}
	}
	return c
}

var crc16Table = func() (t [256]uint16) {
	for i := range t {
		c := uint16(i) << 8
		for range 8 {
			if c&0x8000 != 0 {
				c = c<<1 ^ 0x8005
			} else {
				c <<= 1
			}
		}
		t[i] = c
	}
	return t
}()

// crc16 continues c, the CRC a frame ends with: polynomial x^16 + x^15 + x^2 + 1, initial
// value 0. Over a whole frame, CRC included, it is 0.
func crc16(c uint16, b []byte) uint16 {
	for _, x := range b {
		c = c<<8 ^ crc16Table[byte(c>>8)^x]
	}
	return c
}

// FrameBefore returns the start of the last frame that starts at or before byte
// offset off, and that frame's time. For a stream cut off at off, it is where a
// continuation must start so that no audio is lost or repeated: the frame that was
// cut short is sent again whole.
func FrameBefore(r io.ReadSeeker, size, off int64) (int64, time.Duration, error) {
	info, audioStart, err := readHeader(r)
	if err != nil {
		return 0, 0, err
	}
	if off <= audioStart {
		return audioStart, 0, nil
	}
	off = min(off, size)
	best, bestSample := int64(-1), uint64(0)
	for from := max(audioStart, off-scanWindow); best < 0; from = max(audioStart, from-scanWindow) {
		pos := from
		for {
			o, sample, err := nextFrame(r, info, pos, off+1)
			// Frame numbers only grow; a header that breaks that is audio data that
			// happens to look like one.
			if err != nil || o > off || (best >= 0 && sample <= bestSample) {
				break
			}
			best, bestSample, pos = o, sample, o+1
		}
		if from == audioStart {
			break
		}
	}
	if best < 0 {
		return 0, 0, errors.New("flacseek: no frame before the offset")
	}
	return best, time.Duration(float64(bestSample) / float64(info.sampleRate) * float64(time.Second)), nil
}
