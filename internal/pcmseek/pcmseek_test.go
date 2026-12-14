package pcmseek

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"testing"
	"time"
)

// wav builds a WAV file of frames sample frames, with a LIST chunk before the data
// so the data does not start at a fixed place. ext writes WAVE_FORMAT_EXTENSIBLE.
func wav(tag uint16, bits, rate, ch, frames int, ext bool) []byte {
	var fmtc bytes.Buffer
	le := binary.LittleEndian
	formatTag := tag
	if ext {
		formatTag = 0xfffe
	}
	_ = binary.Write(&fmtc, le, formatTag)
	_ = binary.Write(&fmtc, le, uint16(ch))
	_ = binary.Write(&fmtc, le, uint32(rate))
	_ = binary.Write(&fmtc, le, uint32(rate*ch*bits/8))
	_ = binary.Write(&fmtc, le, uint16(ch*bits/8))
	_ = binary.Write(&fmtc, le, uint16(bits))
	if ext {
		_ = binary.Write(&fmtc, le, uint16(22))
		_ = binary.Write(&fmtc, le, uint16(bits))
		_ = binary.Write(&fmtc, le, uint32(3))
		_ = binary.Write(&fmtc, le, tag)
		fmtc.Write(make([]byte, 14))
	}
	var body bytes.Buffer
	body.WriteString("WAVE")
	chunk(&body, le, "fmt ", fmtc.Bytes())
	chunk(&body, le, "LIST", []byte("INFOISFT\x03\x00\x00\x00ab\x00\x00"))
	chunk(&body, le, "data", make([]byte, frames*ch*bits/8))
	var out bytes.Buffer
	out.WriteString("RIFF")
	_ = binary.Write(&out, le, uint32(body.Len()))
	out.Write(body.Bytes())
	return out.Bytes()
}

// aiff builds an AIFF (or AIFF-C, with comp) file with an SSND data offset of 4
// and an ID3 chunk after the sound data.
func aiff(comp string, bits, rate, ch, frames int) []byte {
	be := binary.BigEndian
	var comm bytes.Buffer
	_ = binary.Write(&comm, be, uint16(ch))
	_ = binary.Write(&comm, be, uint32(frames))
	_ = binary.Write(&comm, be, uint16(bits))
	comm.Write(ext80(float64(rate)))
	if comp != "" {
		comm.WriteString(comp)
		comm.Write([]byte{0, 0})
	}
	var ssnd bytes.Buffer
	_ = binary.Write(&ssnd, be, uint32(4)) // offset
	_ = binary.Write(&ssnd, be, uint32(0)) // block size
	ssnd.Write(make([]byte, 4+frames*ch*((bits+7)/8)))
	var body bytes.Buffer
	if comp != "" {
		body.WriteString("AIFC")
	} else {
		body.WriteString("AIFF")
	}
	chunk(&body, be, "COMM", comm.Bytes())
	chunk(&body, be, "SSND", ssnd.Bytes())
	chunk(&body, be, "ID3 ", []byte("ID3 tags follow the sound data"))
	var out bytes.Buffer
	out.WriteString("FORM")
	_ = binary.Write(&out, be, uint32(body.Len()))
	out.Write(body.Bytes())
	return out.Bytes()
}

func chunk(w *bytes.Buffer, order binary.ByteOrder, id string, b []byte) {
	w.WriteString(id)
	_ = binary.Write(w, order, uint32(len(b)))
	w.Write(b)
	if len(b)%2 == 1 {
		w.WriteByte(0)
	}
}

// ext80 encodes a positive whole number as an 80-bit extended float.
func ext80(v float64) []byte {
	frac, exp := math.Frexp(v) // v = frac * 2^exp, 0.5 <= frac < 1
	b := make([]byte, 10)
	binary.BigEndian.PutUint16(b, uint16(exp-1+16383))
	binary.BigEndian.PutUint64(b[2:], uint64(frac*(1<<64)))
	return b
}

// dataStart finds where the sound data begins by the chunk layout the builders use.
func dataStart(t *testing.T, b []byte) int64 {
	t.Helper()
	if i := bytes.Index(b, []byte("data")); string(b[:4]) == "RIFF" && i > 0 {
		return int64(i + 8)
	}
	if i := bytes.Index(b, []byte("SSND")); i > 0 {
		return int64(i + 8 + 8 + 4)
	}
	t.Fatal("no data chunk")
	return 0
}

func TestOffset(t *testing.T) {
	cases := []struct {
		name string
		file []byte
		want Format
	}{
		{"wav 16/44.1", wav(1, 16, 44100, 2, 44100*3, false), Format{Bits: 16, Rate: 44100, Channels: 2}},
		{"wav extensible 24/48", wav(1, 24, 48000, 2, 48000*3, true), Format{Bits: 24, Rate: 48000, Channels: 2}},
		{"wav mono 32/96", wav(1, 32, 96000, 1, 96000*3, false), Format{Bits: 32, Rate: 96000, Channels: 1}},
		{"aiff 16/44.1", aiff("", 16, 44100, 2, 44100*3), Format{Bits: 16, Rate: 44100, Channels: 2, BigEndian: true}},
		{
			"aiff 24/192",
			aiff("", 24, 192000, 2, 192000*3),
			Format{Bits: 24, Rate: 192000, Channels: 2, BigEndian: true},
		},
		{"aiff-c sowt", aiff("sowt", 16, 48000, 2, 48000*3), Format{Bits: 16, Rate: 48000, Channels: 2}},
		{
			"aiff-c none",
			aiff("NONE", 16, 48000, 2, 48000*3),
			Format{Bits: 16, Rate: 48000, Channels: 2, BigEndian: true},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := bytes.NewReader(c.file)
			start := dataStart(t, c.file)
			frame := int64(c.want.Channels * c.want.Bits / 8)
			for _, tc := range []struct {
				pos, at time.Duration
				frame   int64
			}{
				{0, 0, 0},
				{time.Second, time.Second, int64(c.want.Rate)},
				{1500 * time.Millisecond, 1500 * time.Millisecond, int64(c.want.Rate) * 3 / 2},
				{time.Hour, time.Duration(float64(3*c.want.Rate-1) / float64(c.want.Rate) * float64(time.Second)), int64(3*c.want.Rate - 1)},
			} {
				p, err := Offset(r, int64(len(c.file)), tc.pos)
				if err != nil {
					t.Fatal(err)
				}
				if p.Format != c.want {
					t.Errorf("format: %+v, want %+v", p.Format, c.want)
				}
				if end := start + int64(3*c.want.Rate)*frame; p.End != end {
					t.Errorf("at %v: data ends at %d, want %d", tc.pos, p.End, end)
				}
				if want := start + tc.frame*frame; p.Offset != want || p.At != tc.at {
					t.Errorf("at %v: offset %d at %v, want %d at %v", tc.pos, p.Offset, p.At, want, tc.at)
				}
			}
		})
	}
}

// The sound data ends where the AIFF header's frame count says, also when the
// SSND chunk's size is left unset (0) or the chunk is padded past the frames.
func TestAIFFDataEnd(t *testing.T) {
	file := aiff("", 16, 44100, 2, 44100)
	ssnd := bytes.Index(file, []byte("SSND"))
	start := int64(ssnd + 8 + 8 + 4)
	want := start + 44100*4
	for name, edit := range map[string]func([]byte){
		"as written": func([]byte) {},
		"size 0":     func(b []byte) { binary.BigEndian.PutUint32(b[ssnd+4:], 0) },
		"padded":     func(b []byte) { binary.BigEndian.PutUint32(b[ssnd+4:], binary.BigEndian.Uint32(b[ssnd+4:])+40) },
		"too big":    func(b []byte) { binary.BigEndian.PutUint32(b[ssnd+4:], 1<<30) },
	} {
		b := append([]byte(nil), file...)
		edit(b)
		p, err := Offset(bytes.NewReader(b), int64(len(b)), time.Hour)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if p.End != want || p.Offset != want-4 {
			t.Errorf("%s: offset %d, end %d, want %d, %d", name, p.Offset, p.End, want-4, want)
		}
	}
	// No whole frame of sound data: nothing to start at.
	empty := aiff("", 16, 44100, 2, 0)
	if _, err := Offset(bytes.NewReader(empty), int64(len(empty)), time.Second); err == nil {
		t.Error("AIFF without sound data accepted")
	}
	emptyWAV := wav(1, 16, 44100, 2, 0, false)
	if _, err := Offset(bytes.NewReader(emptyWAV), int64(len(emptyWAV)), time.Second); err == nil {
		t.Error("WAV without sound data accepted")
	}
}

func TestUnsupported(t *testing.T) {
	for name, file := range map[string][]byte{
		"float wav":     wav(3, 32, 48000, 2, 100, false),
		"float ext wav": wav(3, 32, 48000, 2, 100, true),
		"8-bit wav":     wav(1, 8, 8000, 1, 100, false),
		"fl32 aiff-c":   aiff("fl32", 32, 48000, 2, 100),
		"ulaw aiff-c":   aiff("ulaw", 8, 8000, 1, 100),
	} {
		if _, err := Offset(bytes.NewReader(file), int64(len(file)), time.Second); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: %v, want ErrUnsupported", name, err)
		}
	}
	flac := []byte("fLaC\x00\x00\x00\x22000000000000000000")
	if _, err := Offset(bytes.NewReader(flac), int64(len(flac)), time.Second); !errors.Is(err, ErrNotPCM) {
		t.Errorf("flac: %v, want ErrNotPCM", err)
	}
}
