package meta

import (
	"encoding/binary"
	"io"
	"time"

	"github.com/brassy/brassy/internal/binread"
)

// mpegHeader is a decoded MPEG audio frame header (ISO/IEC 11172-3, 13818-3).
type mpegHeader struct {
	version    int // 1, 2, or 25 for MPEG 2.5
	layer      int // 1, 2, 3
	bitrate    int // kbps
	sampleRate int
	padding    int
	mono       bool
}

var mpegBitrates = map[[2]int][16]int{
	{1, 1}: {0, 32, 64, 96, 128, 160, 192, 224, 256, 288, 320, 352, 384, 416, 448, 0},
	{1, 2}: {0, 32, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 384, 0},
	{1, 3}: {0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0},
	{2, 1}: {0, 32, 48, 56, 64, 80, 96, 112, 128, 144, 160, 176, 192, 224, 256, 0},
	{2, 2}: {0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0},
	{2, 3}: {0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0},
}

var mpegSampleRates = map[int][3]int{
	1:  {44100, 48000, 32000},
	2:  {22050, 24000, 16000},
	25: {11025, 12000, 8000},
}

func parseMPEGHeader(b []byte) (mpegHeader, bool) {
	var h mpegHeader
	if len(b) < 4 || b[0] != 0xFF || b[1]&0xE0 != 0xE0 {
		return h, false
	}
	switch (b[1] >> 3) & 0x3 {
	case 0:
		h.version = 25
	case 2:
		h.version = 2
	case 3:
		h.version = 1
	default:
		return h, false
	}
	switch (b[1] >> 1) & 0x3 {
	case 1:
		h.layer = 3
	case 2:
		h.layer = 2
	case 3:
		h.layer = 1
	default:
		return h, false
	}
	brIdx := int(b[2] >> 4)
	srIdx := int((b[2] >> 2) & 0x3)
	if brIdx == 0 || brIdx == 15 || srIdx == 3 {
		return h, false
	}
	tableVer := h.version
	if tableVer == 25 {
		tableVer = 2
	}
	h.bitrate = mpegBitrates[[2]int{tableVer, h.layer}][brIdx]
	h.sampleRate = mpegSampleRates[h.version][srIdx]
	h.padding = int((b[2] >> 1) & 0x1)
	h.mono = (b[3] >> 6) == 3
	return h, true
}

func (h mpegHeader) samplesPerFrame() int {
	switch {
	case h.layer == 1:
		return 384
	case h.layer == 3 && h.version != 1:
		return 576
	default:
		return 1152
	}
}

func (h mpegHeader) frameLen() int {
	if h.layer == 1 {
		return (12*h.bitrate*1000/h.sampleRate + h.padding) * 4
	}
	return h.samplesPerFrame()/8*h.bitrate*1000/h.sampleRate + h.padding
}

// readMP3 parses ID3 tags and the first audio frame, using a Xing/Info or VBRI
// header for the duration when present and a constant-bitrate estimate otherwise.
//
//nolint:gocognit,funlen // a format walk with one branch per box, frame or chunk type; split up it reads worse
func readMP3(r io.ReadSeeker, size int64) (*Info, error) {
	info := &Info{Codec: "mp3", Container: "mp3", MIME: "audio/mpeg"}
	tags := tagSet{}
	var start int64
	tag, err := readID3v2(r, 0)
	if err != nil {
		return nil, err
	}
	if tag != nil {
		start = tag.size
		tags = tag.tags
		info.Picture = tag.picture
	}
	audioEnd := size
	if v1 := readID3v1(r, size); v1 != nil {
		audioEnd -= 128
		if len(tags) == 0 {
			tags = v1
		}
	}

	// Search for two consecutive valid frame headers.
	const searchWindow = 256 << 10
	n := int(min(searchWindow, max(audioEnd-start, 0)))
	buf, err := binread.Full(r, start, n)
	if err != nil {
		return nil, err
	}
	pos, hdr := -1, mpegHeader{}
	for i := 0; i+4 <= len(buf); i++ {
		h, ok := parseMPEGHeader(buf[i:])
		if !ok {
			continue
		}
		next := i + h.frameLen()
		if next+4 <= len(buf) {
			if _, ok := parseMPEGHeader(buf[next:]); !ok {
				continue
			}
		}
		pos, hdr = i, h
		break
	}
	if pos < 0 {
		return nil, errNoAudio
	}
	info.SampleRate = hdr.sampleRate
	info.Channels = 2
	if hdr.mono {
		info.Channels = 1
	}
	frame := buf[pos:]

	// Xing/Info header offset depends on version and channel mode.
	xingOff := 4 + 32
	switch {
	case hdr.version == 1 && hdr.mono:
		xingOff = 4 + 17
	case hdr.version != 1 && !hdr.mono:
		xingOff = 4 + 17
	case hdr.version != 1 && hdr.mono:
		xingOff = 4 + 9
	}
	var frames uint32
	var bytes uint32
	if len(frame) >= xingOff+16 {
		tagID := string(frame[xingOff : xingOff+4])
		if tagID == "Xing" || tagID == "Info" {
			flags := binary.BigEndian.Uint32(frame[xingOff+4:])
			p := xingOff + 8
			if flags&1 != 0 {
				frames = binary.BigEndian.Uint32(frame[p:])
				p += 4
			}
			if flags&2 != 0 && len(frame) >= p+4 {
				bytes = binary.BigEndian.Uint32(frame[p:])
			}
		}
	}
	if frames == 0 && len(frame) >= 36+18 && string(frame[36:40]) == "VBRI" {
		bytes = binary.BigEndian.Uint32(frame[36+10:])
		frames = binary.BigEndian.Uint32(frame[36+14:])
	}
	audioBytes := audioEnd - start - int64(pos)
	if frames > 0 {
		info.Duration = durationFromSamples(uint64(frames)*uint64(hdr.samplesPerFrame()), hdr.sampleRate)
		if bytes == 0 {
			bytes = uint32(audioBytes)
		}
		if info.Duration > 0 {
			info.Bitrate = int(float64(bytes) * 8 / info.Duration.Seconds() / 1000)
		}
	} else if hdr.bitrate > 0 {
		info.Bitrate = hdr.bitrate
		info.Duration = time.Duration(float64(audioBytes*8) / float64(hdr.bitrate*1000) * float64(time.Second))
	}
	tags.apply(info)
	return info, nil
}
