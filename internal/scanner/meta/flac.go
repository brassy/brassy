package meta

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"github.com/brassy/brassy/internal/binread"
)

const (
	flacStreamInfo    = 0
	flacVorbisComment = 4
	flacPicture       = 6
)

// readFLAC parses a native FLAC stream: "fLaC" followed by metadata blocks.
func readFLAC(r io.ReadSeeker, size int64) (*Info, error) {
	return readFLACAt(r, size, 0, nil)
}

func readFLACAt(r io.ReadSeeker, size, start int64, tags tagSet) (*Info, error) {
	if tags == nil {
		tags = tagSet{}
	}
	info := &Info{Codec: "flac", Container: "flac", MIME: "audio/flac", Lossless: true}
	off := start + 4
	haveStreamInfo := false
	for {
		hdr, err := binread.Full(r, off, 4)
		if err != nil {
			return nil, err
		}
		last := hdr[0]&0x80 != 0
		typ := hdr[0] & 0x7F
		n := int(hdr[1])<<16 | int(hdr[2])<<8 | int(hdr[3])
		off += 4
		if off+int64(n) > size {
			return nil, fmt.Errorf("flac: block %d overruns file", typ)
		}
		switch typ {
		case flacStreamInfo, flacVorbisComment, flacPicture:
			if n > maxTagBytes {
				return nil, errors.New("flac: metadata block too large")
			}
			b, err := binread.Full(r, off, n)
			if err != nil {
				return nil, err
			}
			switch typ {
			case flacStreamInfo:
				if err := parseStreamInfo(b, info); err != nil {
					return nil, err
				}
				haveStreamInfo = true
			case flacVorbisComment:
				parseVorbisComment(b, tags, info)
			case flacPicture:
				if p, err := parseFLACPicture(b); err == nil {
					info.Picture = pickPicture(info.Picture, p)
				}
			}
		}
		off += int64(n)
		if last {
			break
		}
	}
	if !haveStreamInfo {
		return nil, errors.New("flac: missing STREAMINFO")
	}
	tags.apply(info)
	return info, nil
}

// parseStreamInfo decodes the 34-byte STREAMINFO block.
func parseStreamInfo(b []byte, info *Info) error {
	if len(b) < 18 {
		return errors.New("flac: short STREAMINFO")
	}
	// Bytes 10..17: 20 bits sample rate, 3 bits channels-1, 5 bits bps-1, 36 bits total samples.
	v := binary.BigEndian.Uint64(b[10:18])
	info.SampleRate = int(v >> 44)
	info.Channels = int((v>>41)&0x7) + 1
	info.BitDepth = int((v>>36)&0x1F) + 1
	total := v & 0xFFFFFFFFF
	info.Duration = durationFromSamples(total, info.SampleRate)
	if info.SampleRate == 0 {
		return errors.New("flac: invalid sample rate")
	}
	return nil
}

// parseVorbisComment decodes a Vorbis comment block (little-endian lengths).
// It is shared by FLAC and Ogg Vorbis/Opus.
func parseVorbisComment(b []byte, tags tagSet, info *Info) {
	rd := func(n int) ([]byte, bool) {
		if n < 0 || len(b) < n {
			return nil, false
		}
		v := b[:n]
		b = b[n:]
		return v, true
	}
	u32 := func() (int, bool) {
		v, ok := rd(4)
		if !ok {
			return 0, false
		}
		return int(binary.LittleEndian.Uint32(v)), true
	}
	vendorLen, ok := u32()
	if !ok {
		return
	}
	if _, ok := rd(vendorLen); !ok {
		return
	}
	count, ok := u32()
	if !ok {
		return
	}
	for range count {
		n, ok := u32()
		if !ok {
			return
		}
		c, ok := rd(n)
		if !ok {
			return
		}
		key, val, found := cutByte(c, '=')
		if !found {
			continue
		}
		if equalFold(key, "METADATA_BLOCK_PICTURE") {
			if raw, err := base64.StdEncoding.DecodeString(string(val)); err == nil {
				if p, err := parseFLACPicture(raw); err == nil {
					info.Picture = pickPicture(info.Picture, p)
				}
			}
			continue
		}
		tags.add(string(key), string(val))
	}
}

// parseFLACPicture decodes a FLAC PICTURE block (big-endian lengths).
func parseFLACPicture(b []byte) (*Picture, error) {
	errShort := errors.New("flac: short PICTURE block")
	if len(b) < 8 {
		return nil, errShort
	}
	p := &Picture{Type: int(binary.BigEndian.Uint32(b))}
	b = b[4:]
	mimeLen := int(binary.BigEndian.Uint32(b))
	b = b[4:]
	if len(b) < mimeLen+4 {
		return nil, errShort
	}
	p.MIME = string(b[:mimeLen])
	b = b[mimeLen:]
	descLen := int(binary.BigEndian.Uint32(b))
	b = b[4:]
	if len(b) < descLen+20 {
		return nil, errShort
	}
	b = b[descLen+16:] // description, width, height, depth, colors
	dataLen := int(binary.BigEndian.Uint32(b))
	b = b[4:]
	if len(b) < dataLen {
		return nil, errShort
	}
	p.Data = b[:dataLen]
	return p, nil
}

func cutByte(b []byte, sep byte) (before, after []byte, found bool) {
	for i, c := range b {
		if c == sep {
			return b[:i], b[i+1:], true
		}
	}
	return b, nil, false
}

func equalFold(b []byte, s string) bool {
	if len(b) != len(s) {
		return false
	}
	for i := range b {
		c := b[i]
		if 'a' <= c && c <= 'z' {
			c -= 'a' - 'A'
		}
		if c != s[i] {
			return false
		}
	}
	return true
}
