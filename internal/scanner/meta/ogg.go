package meta

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"io"

	"github.com/brassy/brassy/internal/binread"
)

// oggReader reassembles packets of the first logical bitstream in an Ogg file (RFC 3533).
type oggReader struct {
	br      *bufio.Reader
	serial  uint32
	started bool
	partial []byte
	queue   [][]byte
	read    int64
}

func (o *oggReader) nextPacket() ([]byte, error) {
	for len(o.queue) == 0 {
		if err := o.readPage(); err != nil {
			return nil, err
		}
	}
	p := o.queue[0]
	o.queue = o.queue[1:]
	return p, nil
}

func (o *oggReader) readPage() error {
	hdr := make([]byte, 27)
	if _, err := io.ReadFull(o.br, hdr); err != nil {
		return err
	}
	if string(hdr[:4]) != "OggS" {
		return errors.New("ogg: lost page sync")
	}
	serial := binary.LittleEndian.Uint32(hdr[14:18])
	nseg := int(hdr[26])
	segs := make([]byte, nseg)
	if _, err := io.ReadFull(o.br, segs); err != nil {
		return err
	}
	total := 0
	for _, s := range segs {
		total += int(s)
	}
	body := make([]byte, total)
	if _, err := io.ReadFull(o.br, body); err != nil {
		return err
	}
	o.read += int64(27 + nseg + total)
	if o.read > maxTagBytes {
		return errors.New("ogg: headers too large")
	}
	if !o.started {
		o.serial = serial
		o.started = true
	} else if serial != o.serial {
		return nil // another multiplexed stream; ignore
	}
	pos := 0
	for _, s := range segs {
		o.partial = append(o.partial, body[pos:pos+int(s)]...)
		pos += int(s)
		if s < 255 {
			o.queue = append(o.queue, o.partial)
			o.partial = nil
		}
	}
	return nil
}

//nolint:gocognit,funlen // a format walk with one branch per box, frame or chunk type; split up it reads worse
func readOgg(r io.ReadSeeker, size int64) (*Info, error) {
	o := &oggReader{br: bufio.NewReaderSize(r, 64<<10)}
	first, err := o.nextPacket()
	if err != nil {
		return nil, err
	}
	info := &Info{Container: "ogg", MIME: "audio/ogg"}
	tags := tagSet{}
	preSkip := 0
	switch {
	case len(first) >= 30 && bytes.HasPrefix(first, []byte("\x01vorbis")):
		info.Codec = "vorbis"
		info.Channels = int(first[11])
		info.SampleRate = int(binary.LittleEndian.Uint32(first[12:16]))
		if nominal := int32(binary.LittleEndian.Uint32(first[20:24])); nominal > 0 {
			info.Bitrate = int(nominal / 1000)
		}
		pkt, err := o.nextPacket()
		if err != nil {
			return nil, err
		}
		if bytes.HasPrefix(pkt, []byte("\x03vorbis")) {
			parseVorbisComment(pkt[7:], tags, info)
		}
	case len(first) >= 19 && bytes.HasPrefix(first, []byte("OpusHead")):
		info.Codec = "opus"
		info.MIME = "audio/ogg; codecs=opus"
		info.Channels = int(first[9])
		preSkip = int(binary.LittleEndian.Uint16(first[10:12]))
		// Opus always decodes at 48 kHz; the header carries the original input rate.
		info.SampleRate = 48000
		pkt, err := o.nextPacket()
		if err != nil {
			return nil, err
		}
		if bytes.HasPrefix(pkt, []byte("OpusTags")) {
			parseVorbisComment(pkt[8:], tags, info)
		}
	case len(first) >= 51 && bytes.HasPrefix(first, []byte("\x7fFLAC")) && string(first[9:13]) == "fLaC":
		// Ogg FLAC mapping: the first packet carries STREAMINFO, later header packets
		// carry the other metadata blocks.
		info.Codec = "flac"
		info.MIME = "audio/ogg; codecs=flac"
		info.Lossless = true
		if err := parseStreamInfo(first[17:], info); err != nil {
			return nil, err
		}
		for range 64 {
			pkt, err := o.nextPacket()
			if err != nil || len(pkt) < 4 {
				break
			}
			typ := pkt[0] & 0x7F
			switch typ {
			case flacVorbisComment:
				parseVorbisComment(pkt[4:], tags, info)
			case flacPicture:
				if p, err := parseFLACPicture(pkt[4:]); err == nil {
					info.Picture = pickPicture(info.Picture, p)
				}
			}
			if pkt[0]&0x80 != 0 {
				break
			}
		}
	default:
		return nil, ErrUnsupported
	}
	if granule := lastGranule(r, size, o.serial); granule > 0 && info.SampleRate > 0 {
		samples := uint64(granule)
		if uint64(preSkip) < samples {
			samples -= uint64(preSkip)
		}
		info.Duration = durationFromSamples(samples, info.SampleRate)
	}
	if info.Codec != "vorbis" || info.Bitrate == 0 {
		info.Bitrate = 0 // computed from file size by the caller
	}
	tags.apply(info)
	return info, nil
}

// lastGranule returns the granule position of the last page of the stream.
func lastGranule(r io.ReadSeeker, size int64, serial uint32) int64 {
	const window = 128 << 10
	start := max(size-window, 0)
	buf, err := binread.Full(r, start, int(size-start))
	if err != nil {
		return 0
	}
	for i := len(buf) - 27; i >= 0; i-- {
		if buf[i] != 'O' || string(buf[i:i+4]) != "OggS" {
			continue
		}
		if binary.LittleEndian.Uint32(buf[i+14:i+18]) != serial {
			continue
		}
		g := int64(binary.LittleEndian.Uint64(buf[i+6 : i+14]))
		if g >= 0 {
			return g
		}
	}
	return 0
}
