package meta

import (
	"encoding/binary"
	"errors"
	"io"
	"math"
	"strings"
)

// readWAV parses a RIFF/WAVE file: the fmt and data chunks, plus tags from an
// embedded ID3v2 chunk ("id3 ") or a LIST/INFO chunk.
//
//nolint:gocognit,funlen // a format walk with one branch per box, frame or chunk type; split up it reads worse
func readWAV(r io.ReadSeeker, size int64) (*Info, error) {
	info := &Info{Codec: "pcm", Container: "wav", MIME: "audio/wav", Lossless: true}
	tags := tagSet{}
	var byteRate uint32
	var dataSize int64 = -1
	var formatTag uint16
	off := int64(12)
	for off+8 <= size {
		hdr, err := readAt(r, off, 8)
		if err != nil {
			break
		}
		id := string(hdr[:4])
		n := int64(binary.LittleEndian.Uint32(hdr[4:8]))
		body := off + 8
		switch id {
		case "fmt ":
			b, err := readAt(r, body, int(min(n, 40)))
			if err != nil || len(b) < 16 {
				return nil, errors.New("wav: short fmt chunk")
			}
			formatTag = binary.LittleEndian.Uint16(b[0:2])
			info.Channels = int(binary.LittleEndian.Uint16(b[2:4]))
			info.SampleRate = int(binary.LittleEndian.Uint32(b[4:8]))
			byteRate = binary.LittleEndian.Uint32(b[8:12])
			info.BitDepth = int(binary.LittleEndian.Uint16(b[14:16]))
			if formatTag == 0xFFFE && len(b) >= 26 { // WAVE_FORMAT_EXTENSIBLE: sub-format GUID
				formatTag = binary.LittleEndian.Uint16(b[24:26])
				if valid := int(binary.LittleEndian.Uint16(b[18:20])); valid > 0 {
					info.BitDepth = valid
				}
			}
		case "data":
			dataSize = n
			if body+n > size { // streaming writers leave the size unset
				dataSize = size - body
			}
		case "id3 ", "ID3 ":
			if t, err := readID3v2(r, body); err == nil && t != nil {
				for k, v := range t.tags {
					tags[k] = append(tags[k], v...)
				}
				info.Picture = pickPicture(info.Picture, t.picture)
			}
		case "LIST":
			if n >= 4 && n < maxTagBytes {
				if b, err := readAt(r, body, int(n)); err == nil && string(b[:4]) == "INFO" {
					parseRIFFInfo(b[4:], tags)
				}
			}
		}
		off = body + n + n%2
	}
	switch formatTag {
	case 1:
	case 3:
		info.Codec = "pcm_float"
	case 0:
		return nil, errors.New("wav: missing fmt chunk")
	default:
		info.Codec = "wav_0x" + strings.ToLower(strings.TrimLeft(hex16(formatTag), "0"))
		info.Lossless = false
	}
	if byteRate > 0 && dataSize > 0 {
		info.Duration = durationFromSamples(uint64(dataSize), int(byteRate))
		info.Bitrate = int(byteRate * 8 / 1000)
	}
	tags.apply(info)
	return info, nil
}

var riffInfoKeys = map[string]string{
	"INAM": "TITLE", "IART": "ARTIST", "IPRD": "ALBUM", "ICRD": "DATE", "IGNR": "GENRE",
	"ITRK": "TRACKNUMBER", "IPRT": "TRACKNUMBER",
}

func parseRIFFInfo(b []byte, tags tagSet) {
	for len(b) >= 8 {
		id := b[:4]
		n := int(binary.LittleEndian.Uint32(b[4:8]))
		b = b[8:]
		if n > len(b) {
			return
		}
		if key, ok := riffInfoKeys[string(id)]; ok && len(tags[key]) == 0 {
			tags.add(key, strings.TrimRight(string(b[:n]), "\x00"))
		}
		b = b[min(n+n%2, len(b)):] // the last chunk may lack its pad byte
	}
}

// readAIFF parses an AIFF or AIFF-C file: COMM for the format and ID3 for tags.
func readAIFF(r io.ReadSeeker, size int64) (*Info, error) {
	info := &Info{Codec: "pcm", Container: "aiff", MIME: "audio/aiff", Lossless: true}
	tags := tagSet{}
	haveComm := false
	off := int64(12)
	for off+8 <= size {
		hdr, err := readAt(r, off, 8)
		if err != nil {
			break
		}
		id := string(hdr[:4])
		n := int64(binary.BigEndian.Uint32(hdr[4:8]))
		body := off + 8
		switch id {
		case "COMM":
			b, err := readAt(r, body, int(min(n, 24)))
			if err != nil || len(b) < 18 {
				return nil, errors.New("aiff: short COMM chunk")
			}
			info.Channels = int(binary.BigEndian.Uint16(b[0:2]))
			frames := binary.BigEndian.Uint32(b[2:6])
			info.BitDepth = int(binary.BigEndian.Uint16(b[6:8]))
			info.SampleRate = int(extended80(b[8:18]))
			info.Duration = durationFromSamples(uint64(frames), info.SampleRate)
			if len(b) >= 22 { // AIFF-C compression type
				switch string(b[18:22]) {
				case "NONE", "sowt", "twos", "in24", "in32", "raw ":
				case "fl32", "FL32", "fl64":
					info.Codec = "pcm_float"
				default:
					info.Codec = strings.ToLower(strings.TrimSpace(string(b[18:22])))
					info.Lossless = false
				}
			}
			haveComm = true
		case "ID3 ", "id3 ":
			if t, err := readID3v2(r, body); err == nil && t != nil {
				for k, v := range t.tags {
					tags[k] = append(tags[k], v...)
				}
				info.Picture = pickPicture(info.Picture, t.picture)
			}
		case "NAME":
			if b, err := readAt(r, body, int(min(n, 1024))); err == nil && len(tags["TITLE"]) == 0 {
				tags.add("TITLE", string(b))
			}
		}
		off = body + n + n%2
	}
	if !haveComm {
		return nil, errors.New("aiff: missing COMM chunk")
	}
	if info.SampleRate > 0 {
		info.Bitrate = info.SampleRate * info.Channels * info.BitDepth / 1000
	}
	tags.apply(info)
	return info, nil
}

// extended80 converts an IEEE 754 80-bit extended float (big-endian) to float64.
func extended80(b []byte) float64 {
	exp := int(binary.BigEndian.Uint16(b[0:2]))
	mant := binary.BigEndian.Uint64(b[2:10])
	sign := 1.0
	if exp&0x8000 != 0 {
		sign = -1
		exp &= 0x7FFF
	}
	if exp == 0 && mant == 0 {
		return 0
	}
	return sign * float64(mant) * math.Pow(2, float64(exp-16383-63))
}

func hex16(v uint16) string {
	const digits = "0123456789abcdef"
	return string([]byte{digits[v>>12&0xF], digits[v>>8&0xF], digits[v>>4&0xF], digits[v&0xF]})
}
