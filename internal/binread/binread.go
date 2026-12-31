// Package binread holds the low-level reads that the audio file parsers share.
package binread

import (
	"encoding/binary"
	"fmt"
	"io"
	"math"
)

// Full reads exactly n bytes at offset off.
func Full(r io.ReadSeeker, off int64, n int) ([]byte, error) {
	if _, err := r.Seek(off, io.SeekStart); err != nil {
		return nil, err
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		return nil, fmt.Errorf("read %d bytes at %d: %w", n, off, err)
	}
	return b, nil
}

// UpTo reads n bytes at offset off. When the file ends first, it returns the bytes
// there were along with the error from io.ReadFull.
func UpTo(r io.ReadSeeker, off int64, n int) ([]byte, error) {
	if _, err := r.Seek(off, io.SeekStart); err != nil {
		return nil, err
	}
	b := make([]byte, n)
	k, err := io.ReadFull(r, b)
	return b[:k], err
}

// Extended80 decodes the big-endian 80-bit IEEE 754 extended float AIFF stores the
// sample rate in.
func Extended80(b []byte) float64 {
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
