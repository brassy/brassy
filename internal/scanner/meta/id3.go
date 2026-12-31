package meta

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"io"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/brassy/brassy/internal/binread"
)

// id3Tag is a parsed ID3v2 tag.
type id3Tag struct {
	size    int64 // total bytes including the 10-byte header (and footer)
	tags    tagSet
	picture *Picture
}

// id3v22Frames maps three-character ID3v2.2 frame ids to their v2.3/2.4 names.
var id3v22Frames = map[string]string{
	"TT2": "TIT2", "TP1": "TPE1", "TP2": "TPE2", "TP3": "TPE3", "TAL": "TALB", "TRK": "TRCK",
	"TPA": "TPOS", "TYE": "TYER", "TOR": "TORY", "TCO": "TCON", "TCM": "TCOM", "TXX": "TXXX",
	"PIC": "APIC", "ULT": "USLT", "UFI": "UFID", "TCP": "TCMP", "COM": "COMM",
}

// id3TextFrames maps text frames to internal tag names.
var id3TextFrames = map[string]string{
	"TIT2": "TITLE", "TPE1": "ARTIST", "TPE2": "ALBUMARTIST", "TPE3": "CONDUCTOR",
	"TALB": "ALBUM", "TRCK": "TRACKNUMBER", "TPOS": "DISCNUMBER", "TDRC": "DATE",
	"TYER": "DATE", "TDOR": "ORIGINALDATE", "TORY": "ORIGINALDATE", "TCON": "GENRE",
	"TCOM": "COMPOSER", "TCMP": "COMPILATION",
}

// readID3v2 parses an ID3v2 tag at offset off. It returns nil if there is none.
func readID3v2(r io.ReadSeeker, off int64) (*id3Tag, error) {
	hdr, err := binread.Full(r, off, 10)
	if err != nil || string(hdr[:3]) != "ID3" {
		return nil, err
	}
	major := hdr[3]
	flags := hdr[5]
	size := int64(syncsafe(hdr[6:10]))
	total := 10 + size
	if flags&0x10 != 0 {
		total += 10 // footer
	}
	t := &id3Tag{size: total, tags: tagSet{}}
	if major < 2 || major > 4 || size > maxTagBytes {
		return t, nil // unknown version: skip it but keep the size
	}
	body, err := binread.Full(r, off+10, int(size))
	if err != nil {
		return t, nil //nolint:nilerr // a truncated tag is skipped; the audio may still be readable
	}
	if flags&0x80 != 0 && major < 4 {
		body = unsync(body)
	}
	if flags&0x40 != 0 { // extended header
		switch major {
		case 3:
			if len(body) >= 4 {
				n := int(binary.BigEndian.Uint32(body)) + 4
				body = body[min(n, len(body)):]
			}
		case 4:
			if len(body) >= 4 {
				n := syncsafe(body[:4])
				body = body[min(n, len(body)):]
			}
		}
	}
	t.parseFrames(body, major)
	return t, nil
}

func (t *id3Tag) parseFrames(b []byte, major byte) {
	idLen, hdrLen := 4, 10
	if major == 2 {
		idLen, hdrLen = 3, 6
	}
	for len(b) >= hdrLen {
		if b[0] == 0 {
			return // padding
		}
		id := string(b[:idLen])
		var size int
		var fflags uint16
		switch major {
		case 2:
			size = int(b[3])<<16 | int(b[4])<<8 | int(b[5])
		case 3:
			size = int(binary.BigEndian.Uint32(b[4:8]))
			fflags = binary.BigEndian.Uint16(b[8:10])
		default:
			size = syncsafe(b[4:8])
			fflags = binary.BigEndian.Uint16(b[8:10])
		}
		b = b[hdrLen:]
		if size < 0 || size > len(b) {
			return
		}
		data := b[:size]
		b = b[size:]
		if major == 2 {
			if v3, ok := id3v22Frames[id]; ok {
				id = v3
			} else {
				continue
			}
		}
		data, ok := frameData(data, major, fflags)
		if !ok {
			continue
		}
		t.frame(id, data, major)
	}
}

// frameData undoes per-frame compression and unsynchronisation.
func frameData(data []byte, major byte, flags uint16) ([]byte, bool) {
	switch major {
	case 3:
		if flags&0x0040 != 0 { // encrypted
			return nil, false
		}
		if flags&0x0080 != 0 { // zlib, preceded by a 4-byte decompressed size
			if len(data) < 4 {
				return nil, false
			}
			return inflate(data[4:])
		}
	case 4:
		if flags&0x0004 != 0 {
			return nil, false
		}
		if flags&0x0001 != 0 { // data length indicator
			if len(data) < 4 {
				return nil, false
			}
			data = data[4:]
		}
		if flags&0x0002 != 0 {
			data = unsync(data)
		}
		if flags&0x0008 != 0 {
			return inflate(data)
		}
	}
	return data, true
}

func inflate(b []byte) ([]byte, bool) {
	zr, err := zlib.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, false
	}
	out, err := io.ReadAll(io.LimitReader(zr, maxTagBytes))
	return out, err == nil
}

func (t *id3Tag) frame(id string, data []byte, major byte) {
	switch id {
	case "TXXX":
		if len(data) < 1 {
			return
		}
		parts := decodeTextList(data[0], data[1:])
		if len(parts) >= 2 {
			for _, v := range parts[1:] {
				t.tags.add(parts[0], v)
			}
		}
	case "UFID":
		owner, val, ok := cutByte(data, 0)
		if ok && string(owner) == "http://musicbrainz.org" {
			t.tags.add("MUSICBRAINZ_TRACKID", string(val))
		}
	case "USLT":
		// encoding, 3-byte language, content descriptor, text
		if len(data) < 4 {
			return
		}
		parts := decodeTextList(data[0], data[4:])
		if len(parts) >= 2 {
			t.tags.add("LYRICS", strings.Join(parts[1:], "\n"))
		}
	case "APIC":
		if p := parseAPIC(data, major); p != nil {
			t.picture = pickPicture(t.picture, p)
		}
	case "TCON":
		if len(data) < 1 {
			return
		}
		for _, g := range decodeTextList(data[0], data[1:]) {
			for _, gg := range expandID3Genre(g) {
				t.tags.add("GENRE", gg)
			}
		}
	default:
		name, ok := id3TextFrames[id]
		if !ok || len(data) < 1 {
			return
		}
		for _, v := range decodeTextList(data[0], data[1:]) {
			t.tags.add(name, v)
		}
	}
}

func parseAPIC(data []byte, major byte) *Picture {
	if len(data) < 2 {
		return nil
	}
	enc := data[0]
	data = data[1:]
	p := &Picture{}
	if major == 2 {
		if len(data) < 4 {
			return nil
		}
		switch strings.ToUpper(string(data[:3])) {
		case "PNG":
			p.MIME = "image/png"
		default:
			p.MIME = "image/jpeg"
		}
		data = data[3:]
	} else {
		m, rest, ok := cutByte(data, 0)
		if !ok {
			return nil
		}
		p.MIME = strings.ToLower(string(m))
		if p.MIME != "" && !strings.Contains(p.MIME, "/") {
			p.MIME = "image/" + p.MIME
		}
		data = rest
	}
	if len(data) < 1 {
		return nil
	}
	p.Type = int(data[0])
	data = data[1:]
	_, rest := splitText(enc, data)
	p.Data = rest
	return p
}

// splitText returns the first terminated string in b and the remaining bytes.
func splitText(enc byte, b []byte) (string, []byte) {
	if enc == 1 || enc == 2 {
		for i := 0; i+1 < len(b); i += 2 {
			if b[i] == 0 && b[i+1] == 0 {
				return decodeText(enc, b[:i]), b[i+2:]
			}
		}
		return decodeText(enc, b), nil
	}
	before, after, ok := bytes.Cut(b, []byte{0})
	if !ok {
		return decodeText(enc, b), nil
	}
	return decodeText(enc, before), after
}

// decodeTextList decodes a text frame body that may hold several NUL-separated strings.
func decodeTextList(enc byte, b []byte) []string {
	var out []string
	for len(b) > 0 {
		var s string
		s, b = splitText(enc, b)
		out = append(out, s)
	}
	// Trailing terminators produce empty strings; drop them but keep empty descriptors at index 0.
	for len(out) > 1 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return out
}

func decodeText(enc byte, b []byte) string {
	switch enc {
	case 0: // ISO-8859-1
		r := make([]rune, len(b))
		for i, c := range b {
			r[i] = rune(c)
		}
		return string(r)
	case 1, 2: // UTF-16 with BOM, UTF-16BE
		bigEndian := enc == 2
		if len(b) >= 2 {
			switch {
			case b[0] == 0xFF && b[1] == 0xFE:
				bigEndian, b = false, b[2:]
			case b[0] == 0xFE && b[1] == 0xFF:
				bigEndian, b = true, b[2:]
			}
		}
		u := make([]uint16, len(b)/2)
		for i := range u {
			if bigEndian {
				u[i] = binary.BigEndian.Uint16(b[2*i:])
			} else {
				u[i] = binary.LittleEndian.Uint16(b[2*i:])
			}
		}
		return string(utf16.Decode(u))
	default: // UTF-8
		return string(b)
	}
}

func syncsafe(b []byte) int {
	return int(b[0]&0x7F)<<21 | int(b[1]&0x7F)<<14 | int(b[2]&0x7F)<<7 | int(b[3]&0x7F)
}

// unsync reverses the ID3 unsynchronisation scheme (0xFF 0x00 -> 0xFF).
func unsync(b []byte) []byte {
	if !bytes.Contains(b, []byte{0xFF, 0x00}) {
		return b
	}
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		out = append(out, b[i])
		if b[i] == 0xFF && i+1 < len(b) && b[i+1] == 0x00 {
			i++
		}
	}
	return out
}

// expandID3Genre resolves ID3v1 numeric genre references such as "(17)", "17" or "(17)Rock".
func expandID3Genre(s string) []string {
	s = strings.TrimSpace(s)
	if n, err := strconv.Atoi(s); err == nil {
		if g := id3v1Genre(n); g != "" {
			return []string{g}
		}
		return nil
	}
	if !strings.HasPrefix(s, "(") {
		return []string{s}
	}
	var out []string
	for strings.HasPrefix(s, "(") {
		end := strings.IndexByte(s, ')')
		if end < 0 {
			break
		}
		ref := s[1:end]
		s = s[end+1:]
		switch ref {
		case "RX":
			out = append(out, "Remix")
		case "CR":
			out = append(out, "Cover")
		default:
			if n, err := strconv.Atoi(ref); err == nil {
				if g := id3v1Genre(n); g != "" {
					out = append(out, g)
				}
			}
		}
	}
	if s = strings.TrimSpace(s); s != "" {
		out = append(out[:0], s) // a refinement string overrides the references
	}
	return out
}

// id3v1Genres are the 80 genres defined by the original ID3v1 specification.
var id3v1Genres = [...]string{
	"Blues", "Classic Rock", "Country", "Dance", "Disco", "Funk", "Grunge", "Hip-Hop", "Jazz",
	"Metal", "New Age", "Oldies", "Other", "Pop", "R&B", "Rap", "Reggae", "Rock", "Techno",
	"Industrial", "Alternative", "Ska", "Death Metal", "Pranks", "Soundtrack", "Euro-Techno",
	"Ambient", "Trip-Hop", "Vocal", "Jazz+Funk", "Fusion", "Trance", "Classical", "Instrumental",
	"Acid", "House", "Game", "Sound Clip", "Gospel", "Noise", "AlternRock", "Bass", "Soul",
	"Punk", "Space", "Meditative", "Instrumental Pop", "Instrumental Rock", "Ethnic", "Gothic",
	"Darkwave", "Techno-Industrial", "Electronic", "Pop-Folk", "Eurodance", "Dream",
	"Southern Rock", "Comedy", "Cult", "Gangsta", "Top 40", "Christian Rap", "Pop/Funk", "Jungle",
	"Native American", "Cabaret", "New Wave", "Psychadelic", "Rave", "Showtunes", "Trailer",
	"Lo-Fi", "Tribal", "Acid Punk", "Acid Jazz", "Polka", "Retro", "Musical", "Rock & Roll",
	"Hard Rock",
}

func id3v1Genre(n int) string {
	if n >= 0 && n < len(id3v1Genres) {
		return id3v1Genres[n]
	}
	return ""
}

// readID3v1 reads the 128-byte ID3v1 tag at the end of the file, if present.
func readID3v1(r io.ReadSeeker, size int64) tagSet {
	if size < 128 {
		return nil
	}
	b, err := binread.Full(r, size-128, 128)
	if err != nil || string(b[:3]) != "TAG" {
		return nil
	}
	str := func(x []byte) string {
		if i := bytes.IndexByte(x, 0); i >= 0 {
			x = x[:i]
		}
		return strings.TrimSpace(decodeText(0, x))
	}
	t := tagSet{}
	t.add("TITLE", str(b[3:33]))
	t.add("ARTIST", str(b[33:63]))
	t.add("ALBUM", str(b[63:93]))
	t.add("DATE", str(b[93:97]))
	if b[125] == 0 && b[126] != 0 { // ID3v1.1 track number
		t.add("TRACKNUMBER", strconv.Itoa(int(b[126])))
	}
	t.add("GENRE", id3v1Genre(int(b[127])))
	return t
}

var errNoAudio = errors.New("no audio frames found")

// readID3Prefixed handles files starting with an ID3v2 tag: usually MP3, sometimes FLAC.
func readID3Prefixed(r io.ReadSeeker, size int64) (*Info, error) {
	tag, err := readID3v2(r, 0)
	if err != nil {
		return nil, err
	}
	off := int64(0)
	if tag != nil {
		off = tag.size
	}
	if b, err := binread.Full(r, off, 4); err == nil && string(b) == "fLaC" {
		var tags tagSet
		if tag != nil {
			tags = tag.tags
		}
		info, err := readFLACAt(r, size, off, tags)
		if err == nil && info.Picture == nil && tag != nil {
			info.Picture = tag.picture
		}
		return info, err
	}
	return readMP3(r, size)
}
