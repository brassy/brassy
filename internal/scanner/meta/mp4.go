package meta

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/brassy/brassy/internal/binread"
)

// mp4Atom is a box header in an ISO base media file (ISO/IEC 14496-12).
type mp4Atom struct {
	typ        string
	start      int64 // offset of the box header
	dataOff    int64 // offset of the payload
	size       int64 // total size including header
	dataLength int64
}

func readAtomHeader(r io.ReadSeeker, off, end int64) (mp4Atom, error) {
	b, err := binread.Full(r, off, 8)
	if err != nil {
		return mp4Atom{}, err
	}
	a := mp4Atom{typ: string(b[4:8]), start: off, dataOff: off + 8}
	size := int64(binary.BigEndian.Uint32(b))
	switch size {
	case 1:
		ext, err := binread.Full(r, off+8, 8)
		if err != nil {
			return a, err
		}
		size = int64(binary.BigEndian.Uint64(ext))
		a.dataOff += 8
	case 0:
		size = end - off
	}
	if size < a.dataOff-off || size > end-off {
		return a, errors.New("mp4: invalid box size")
	}
	a.size = size
	a.dataLength = off + size - a.dataOff
	return a, nil
}

// walkAtoms calls fn for each child box in [off, end).
func walkAtoms(r io.ReadSeeker, off, end int64, fn func(a mp4Atom) error) error {
	for off+8 <= end {
		a, err := readAtomHeader(r, off, end)
		if err != nil {
			return err
		}
		if err := fn(a); err != nil {
			return err
		}
		off += a.size
	}
	return nil
}

// maxBoxDepth limits box nesting inside a track; an audio track needs three levels.
const maxBoxDepth = 8

type mp4State struct {
	info      *Info
	tags      tagSet
	timescale uint32
	duration  uint64
	isAudio   bool
}

func readMP4(r io.ReadSeeker, size int64) (*Info, error) {
	st := &mp4State{info: &Info{Container: "mp4", MIME: "audio/mp4"}, tags: tagSet{}}
	foundMoov := false
	err := walkAtoms(r, 0, size, func(a mp4Atom) error {
		if a.typ == "moov" {
			foundMoov = true
			return st.moov(r, a)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if !foundMoov {
		return nil, errors.New("mp4: no moov box")
	}
	if st.info.Codec == "" {
		return nil, errors.New("mp4: no audio track")
	}
	if st.info.Duration == 0 && st.timescale > 0 {
		st.info.Duration = durationFromSamples(st.duration, int(st.timescale))
	}
	st.tags.apply(st.info)
	return st.info, nil
}

func (st *mp4State) moov(r io.ReadSeeker, moov mp4Atom) error {
	end := moov.dataOff + moov.dataLength
	return walkAtoms(r, moov.dataOff, end, func(a mp4Atom) error {
		switch a.typ {
		case "mvhd":
			var err error
			st.timescale, st.duration, err = readMediaHeader(r, a)
			return err
		case "trak":
			if st.info.Codec == "" {
				return st.trak(r, a)
			}
		case "udta":
			return walkAtoms(r, a.dataOff, a.dataOff+a.dataLength, func(c mp4Atom) error {
				if c.typ == "meta" {
					return st.meta(r, c)
				}
				return nil
			})
		case "meta":
			return st.meta(r, a)
		}
		return nil
	})
}

// readMediaHeader reads the timescale and duration of an mvhd or mdhd box.
func readMediaHeader(r io.ReadSeeker, a mp4Atom) (timescale uint32, duration uint64, err error) {
	b, err := binread.Full(r, a.dataOff, int(min(a.dataLength, 32)))
	if err != nil {
		return 0, 0, err
	}
	switch {
	case len(b) >= 32 && b[0] == 1:
		return binary.BigEndian.Uint32(b[20:24]), binary.BigEndian.Uint64(b[24:32]), nil
	case len(b) >= 20 && b[0] != 1:
		return binary.BigEndian.Uint32(b[12:16]), uint64(binary.BigEndian.Uint32(b[16:20])), nil
	}
	return 0, 0, fmt.Errorf("mp4: short %s box", a.typ)
}

func (st *mp4State) trak(r io.ReadSeeker, trak mp4Atom) error {
	var mdhdScale uint32
	var mdhdDur uint64
	st.isAudio = false
	var visit func(a mp4Atom, depth int) error
	visit = func(a mp4Atom, depth int) error {
		switch a.typ {
		case "mdia", "minf", "stbl":
			if depth == maxBoxDepth {
				return errors.New("mp4: boxes nested too deeply")
			}
			return walkAtoms(r, a.dataOff, a.dataOff+a.dataLength, func(c mp4Atom) error {
				return visit(c, depth+1)
			})
		case "mdhd":
			var err error
			mdhdScale, mdhdDur, err = readMediaHeader(r, a)
			return err
		case "hdlr":
			b, err := binread.Full(r, a.dataOff, int(min(a.dataLength, 12)))
			if err != nil {
				return err
			}
			st.isAudio = len(b) >= 12 && string(b[8:12]) == "soun"
		case "stsd":
			if st.isAudio {
				return st.stsd(r, a)
			}
		}
		return nil
	}
	err := walkAtoms(r, trak.dataOff, trak.dataOff+trak.dataLength, func(a mp4Atom) error {
		return visit(a, 0)
	})
	if err != nil {
		return err
	}
	if st.info.Codec != "" && mdhdScale > 0 {
		st.info.Duration = durationFromSamples(mdhdDur, int(mdhdScale))
	}
	return nil
}

func (st *mp4State) stsd(r io.ReadSeeker, a mp4Atom) error {
	// full box header (4) + entry count (4), then sample entries.
	off := a.dataOff + 8
	end := a.dataOff + a.dataLength
	if off+8 > end {
		return nil
	}
	entry, err := readAtomHeader(r, off, end)
	if err != nil {
		return err
	}
	// AudioSampleEntry: 6 reserved + 2 data ref + 8 reserved + channels(2) + samplesize(2)
	// + 4 reserved + samplerate(4, 16.16) = 28 bytes, followed by child boxes.
	if entry.dataLength < 28 {
		return nil
	}
	b, err := binread.Full(r, entry.dataOff, 28)
	if err != nil {
		return err
	}
	info := st.info
	info.Channels = int(binary.BigEndian.Uint16(b[16:18]))
	info.BitDepth = int(binary.BigEndian.Uint16(b[18:20]))
	info.SampleRate = int(binary.BigEndian.Uint32(b[24:28]) >> 16)
	switch entry.typ {
	case "alac":
		info.Codec, info.Lossless = "alac", true
	case "mp4a":
		info.Codec = "aac"
		info.BitDepth = 0
	case "fLaC":
		info.Codec, info.Lossless = "flac", true
	case "Opus":
		info.Codec = "opus"
		info.BitDepth = 0
	default:
		info.Codec = strings.TrimSpace(strings.ToLower(entry.typ))
		info.BitDepth = 0
	}
	// Child boxes carry the precise parameters.
	return walkAtoms(r, entry.dataOff+28, entry.dataOff+entry.dataLength, func(c mp4Atom) error {
		switch c.typ {
		case "alac":
			// ALACSpecificConfig after a 4-byte full box header.
			cb, err := binread.Full(r, c.dataOff, int(min(c.dataLength, 28)))
			if err != nil || len(cb) < 28 {
				return nil //nolint:nilerr // optional box; keep the sample entry values
			}
			info.BitDepth = int(cb[9])
			info.Channels = int(cb[13])
			if br := binary.BigEndian.Uint32(cb[20:24]); br > 0 {
				info.Bitrate = int(br / 1000)
			}
			if sr := binary.BigEndian.Uint32(cb[24:28]); sr > 0 {
				info.SampleRate = int(sr)
			}
		case "esds":
			cb, err := binread.Full(r, c.dataOff, int(min(c.dataLength, 256)))
			if err != nil || len(cb) < 4 {
				return nil //nolint:nilerr // optional box; keep the sample entry values
			}
			if br := esdsAvgBitrate(cb[4:]); br > 0 {
				info.Bitrate = br / 1000
			}
		}
		return nil
	})
}

// esdsAvgBitrate finds the DecoderConfigDescriptor (tag 0x04) in an ES descriptor
// (ISO/IEC 14496-1) and returns its avgBitrate.
func esdsAvgBitrate(b []byte) int {
	for i := 0; i < len(b); {
		tag := b[i]
		i++
		n := 0
		for k := 0; k < 4 && i < len(b); k++ {
			c := b[i]
			i++
			n = n<<7 | int(c&0x7F)
			if c&0x80 == 0 {
				break
			}
		}
		switch tag {
		case 0x03: // ES_Descriptor: ES_ID(2) + flags(1) [+ optional fields]
			if i+3 > len(b) {
				return 0
			}
			flags := b[i+2]
			i += 3
			if flags&0x80 != 0 {
				i += 2
			}
			if flags&0x40 != 0 && i < len(b) {
				i += 1 + int(b[i])
			}
			if flags&0x20 != 0 {
				i += 2
			}
		case 0x04: // objectType(1) streamType(1) bufferSize(3) maxBitrate(4) avgBitrate(4)
			if i+13 > len(b) {
				return 0
			}
			return int(binary.BigEndian.Uint32(b[i+9 : i+13]))
		default:
			i += n
		}
	}
	return 0
}

func (st *mp4State) meta(r io.ReadSeeker, meta mp4Atom) error {
	off := meta.dataOff
	end := meta.dataOff + meta.dataLength
	// ISO 'meta' is a full box (4 bytes version/flags); QuickTime 'meta' is not.
	if b, err := binread.Full(r, off, 8); err == nil && string(b[4:8]) != "hdlr" {
		off += 4
	}
	return walkAtoms(r, off, end, func(a mp4Atom) error {
		if a.typ != "ilst" {
			return nil
		}
		return walkAtoms(r, a.dataOff, a.dataOff+a.dataLength, func(item mp4Atom) error {
			if item.dataLength > maxTagBytes {
				return nil
			}
			st.ilstItem(r, item)
			return nil
		})
	})
}

// mp4Keys maps iTunes metadata item names to internal tag names.
var mp4Keys = map[string]string{
	"\xa9nam": "TITLE", "\xa9ART": "ARTIST", "aART": "ALBUMARTIST", "\xa9alb": "ALBUM",
	"\xa9day": "DATE", "\xa9gen": "GENRE", "\xa9wrt": "COMPOSER", "\xa9lyr": "LYRICS",
}

//nolint:gocognit // a format walk with one branch per box, frame or chunk type; split up it reads worse
func (st *mp4State) ilstItem(r io.ReadSeeker, item mp4Atom) {
	var name string
	var values [][]byte
	var types []uint32
	_ = walkAtoms(r, item.dataOff, item.dataOff+item.dataLength, func(c mp4Atom) error {
		b, err := binread.Full(r, c.dataOff, int(c.dataLength))
		if err != nil {
			return err
		}
		switch c.typ {
		case "name":
			if len(b) >= 4 {
				name = string(b[4:])
			}
		case "data":
			if len(b) >= 8 {
				types = append(types, binary.BigEndian.Uint32(b[:4])&0xFFFFFF)
				values = append(values, b[8:])
			}
		}
		return nil
	})
	if len(values) == 0 {
		return
	}
	switch item.typ {
	case "trkn", "disk":
		v := values[0]
		if len(v) >= 6 {
			n := int(binary.BigEndian.Uint16(v[2:4]))
			total := int(binary.BigEndian.Uint16(v[4:6]))
			key := "TRACKNUMBER"
			if item.typ == "disk" {
				key = "DISCNUMBER"
			}
			s := strconv.Itoa(n)
			if total > 0 {
				s += "/" + strconv.Itoa(total)
			}
			st.tags.add(key, s)
		}
	case "cpil":
		if len(values[0]) > 0 && values[0][len(values[0])-1] != 0 {
			st.tags.add("COMPILATION", "1")
		}
	case "gnre":
		if v := values[0]; len(v) >= 2 {
			if g := id3v1Genre(int(binary.BigEndian.Uint16(v)) - 1); g != "" {
				st.tags.add("GENRE", g)
			}
		}
	case "covr":
		for i, v := range values {
			mime := ""
			switch types[i] {
			case 13:
				mime = "image/jpeg"
			case 14:
				mime = "image/png"
			}
			st.info.Picture = pickPicture(st.info.Picture, &Picture{MIME: mime, Type: 3, Data: v})
		}
	case "----":
		if name != "" {
			for _, v := range values {
				st.tags.add(name, string(v))
			}
		}
	default:
		if key, ok := mp4Keys[item.typ]; ok {
			for _, v := range values {
				st.tags.add(key, string(v))
			}
		}
	}
}
