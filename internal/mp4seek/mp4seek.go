// Package mp4seek lets a player that seeks by restarting the stream start an M4A
// (AAC or ALAC in MP4) file at a given time.
//
// An MP4 decoder finds the audio frames through the sample tables in the moov box,
// so the bytes from the middle of the file do not play by themselves. Header
// builds a new file head instead: the ftyp box, a moov whose tables start at the
// frame playing at the position, with the chunk offsets moved to match, and an
// mdat header. The audio then follows as the file's own bytes from that frame to
// the end of its mdat. The format is described in ISO/IEC 14496-12 and 14496-14.
package mp4seek

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"time"
)

// ErrUnsupported is returned for MP4 files this package cannot start mid-file:
// fragmented files, more than one track, or tables it does not understand.
var ErrUnsupported = errors.New("mp4seek: file layout not supported")

// maxMoov bounds the moov box read into memory; one with a large cover still fits.
const maxMoov = 64 << 20

// Point is where a stream started at a position begins.
type Point struct {
	Sample int64         // the first sample (audio frame) to play, from 0
	At     time.Duration // the time it plays at
	// End is where the audio from Sample on ends: the end of its mdat.
	End int64
	// MoovLast is set when the file keeps its moov after the audio, so even a
	// stream from the start needs a rebuilt head to be played as it comes in.
	MoovLast bool
}

// Offset finds the sample that plays at pos in the file r of size bytes. It fails
// when the stream cannot be cut there, so Header will build its head.
func Offset(r io.ReadSeeker, size int64, pos time.Duration) (Point, error) {
	f, err := parse(r, size)
	if err != nil {
		return Point{}, err
	}
	return f.offset(pos)
}

func (f *file) offset(pos time.Duration) (Point, error) {
	// The start is sample 0, before the encoder delay the edit list skips: the
	// whole file, as it plays.
	k := int64(0)
	if pos > 0 {
		k = f.sampleAt(f.editStart + int64(math.Round(pos.Seconds()*float64(f.timescale))))
	}
	// The same checks as Header: the audio from k on must lie in one mdat, in order.
	// The tables are rewritten in place, so they are read before.
	at, moovLast := f.position(k), f.moovLast
	_, _, end, err := f.header(k)
	if err != nil {
		return Point{}, err
	}
	return Point{Sample: k, At: at, End: end, MoovLast: moovLast}, nil
}

// Header returns the head of a stream that starts at sample: the ftyp box, the
// rewritten moov and an mdat header. The file's bytes [from, end) follow it.
func Header(r io.ReadSeeker, size int64, sample int64) (head []byte, from, end int64, err error) {
	f, err := parse(r, size)
	if err != nil {
		return nil, 0, 0, err
	}
	if sample < 0 || sample >= f.samples() {
		return nil, 0, 0, fmt.Errorf("mp4seek: sample %d of %d", sample, f.samples())
	}
	return f.header(sample)
}

// box is an MP4 box: its payload, or for the containers on the way to the
// sample tables, its children.
type box struct {
	typ      string
	payload  []byte
	children []*box
}

// containers are the boxes parsed into children, on the way to the sample tables.
var containers = map[string]bool{"moov": true, "trak": true, "mdia": true, "minf": true, "stbl": true, "edts": true}

func (b *box) child(typ string) *box {
	for _, c := range b.children {
		if c.typ == typ {
			return c
		}
	}
	return nil
}

func (b *box) count(typ string) int {
	n := 0
	for _, c := range b.children {
		if c.typ == typ {
			n++
		}
	}
	return n
}

func (b *box) remove(typ string) {
	kept := b.children[:0]
	for _, c := range b.children {
		if c.typ != typ {
			kept = append(kept, c)
		}
	}
	b.children = kept
}

func (b *box) bytes() []byte {
	var body []byte
	if b.children != nil {
		for _, c := range b.children {
			body = append(body, c.bytes()...)
		}
	} else {
		body = b.payload
	}
	out := make([]byte, 0, 16+len(body))
	if len(body)+8 <= math.MaxUint32 {
		out = binary.BigEndian.AppendUint32(out, uint32(8+len(body)))
		out = append(out, b.typ...)
	} else {
		out = binary.BigEndian.AppendUint32(out, 1)
		out = append(out, b.typ...)
		out = binary.BigEndian.AppendUint64(out, uint64(16+len(body)))
	}
	return append(out, body...)
}

// parseBoxes splits b into boxes, descending into containers.
func parseBoxes(b []byte) ([]*box, error) {
	var out []*box
	for len(b) > 0 {
		if len(b) < 8 {
			return nil, errors.New("mp4seek: truncated box")
		}
		size, hdr := int64(binary.BigEndian.Uint32(b)), 8
		typ := string(b[4:8])
		switch size {
		case 0:
			size = int64(len(b))
		case 1:
			if len(b) < 16 {
				return nil, errors.New("mp4seek: truncated box")
			}
			size, hdr = int64(binary.BigEndian.Uint64(b[8:])), 16
		}
		if size < int64(hdr) || size > int64(len(b)) {
			return nil, fmt.Errorf("mp4seek: bad %q box size %d", typ, size)
		}
		bx := &box{typ: typ, payload: b[hdr:size]}
		if containers[typ] {
			children, err := parseBoxes(bx.payload)
			if err != nil {
				return nil, err
			}
			bx.children, bx.payload = children, nil
			if bx.children == nil {
				bx.children = []*box{}
			}
		}
		out = append(out, bx)
		b = b[size:]
	}
	return out, nil
}

// topBox is a top-level box of the file.
type topBox struct {
	typ             string
	off, hdr, total int64
}

// file is a parsed M4A file with one audio track.
type file struct {
	ftyp      []byte
	moov      *box
	moovLast  bool // the moov follows an mdat
	stbl      *box
	mdat      []topBox
	timescale int64
	editStart int64 // media time the edit list starts playing at (the encoder delay)

	stts       [][2]int64 // sample count, delta
	fixedSize  int64
	sizes      []int64
	sampleN    int64
	chunkFirst []int64 // per chunk: its first sample
	chunkN     []int64 // per chunk: its sample count
	chunkDesc  []uint32
	offsets    []int64
	co64       bool
}

//nolint:gocognit,funlen // a format walk with one branch per box, frame or chunk type; split up it reads worse
func parse(r io.ReadSeeker, size int64) (*file, error) {
	var tops []topBox
	for off := int64(0); off+8 <= size; {
		h, err := readAt(r, off, 16)
		if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, err
		}
		if len(h) < 8 {
			break
		}
		total, hdr := int64(binary.BigEndian.Uint32(h)), int64(8)
		switch total {
		case 0:
			total = size - off
		case 1:
			if len(h) < 16 {
				return nil, errors.New("mp4seek: truncated box")
			}
			total, hdr = int64(binary.BigEndian.Uint64(h[8:])), 16
		}
		if total < hdr || off+total > size {
			return nil, fmt.Errorf("mp4seek: bad top-level box at %d", off)
		}
		tops = append(tops, topBox{typ: string(h[4:8]), off: off, hdr: hdr, total: total})
		off += total
	}
	f := &file{}
	for _, t := range tops {
		switch t.typ {
		case "ftyp":
			b, err := readAt(r, t.off, int(t.total))
			if err != nil {
				return nil, err
			}
			f.ftyp = b
		case "moov":
			if t.total > maxMoov {
				return nil, fmt.Errorf("%w: moov of %d bytes", ErrUnsupported, t.total)
			}
			b, err := readAt(r, t.off, int(t.total))
			if err != nil {
				return nil, err
			}
			boxes, err := parseBoxes(b)
			if err != nil {
				return nil, err
			}
			f.moov = boxes[0]
		case "mdat":
			f.mdat = append(f.mdat, t)
			if f.moov == nil {
				f.moovLast = true
			}
		case "moof":
			return nil, fmt.Errorf("%w: fragmented", ErrUnsupported)
		}
	}
	if f.ftyp == nil || f.moov == nil || len(f.mdat) == 0 {
		return nil, errors.New("mp4seek: not an MP4 file")
	}
	if f.moov.child("mvex") != nil {
		return nil, fmt.Errorf("%w: fragmented", ErrUnsupported)
	}
	if f.moov.count("trak") != 1 {
		return nil, fmt.Errorf("%w: %d tracks", ErrUnsupported, f.moov.count("trak"))
	}
	trak := f.moov.child("trak")
	mdia := trak.child("mdia")
	if mdia == nil || mdia.child("mdhd") == nil || mdia.child("minf") == nil ||
		mdia.child("minf").child("stbl") == nil {
		return nil, errors.New("mp4seek: no sample tables")
	}
	f.stbl = mdia.child("minf").child("stbl")
	for _, t := range []string{"ctts", "stss", "stz2"} {
		if f.stbl.child(t) != nil {
			return nil, fmt.Errorf("%w: %s box", ErrUnsupported, t)
		}
	}
	mdhd := mdia.child("mdhd").payload
	switch {
	case len(mdhd) >= 20 && mdhd[0] == 0:
		f.timescale = int64(binary.BigEndian.Uint32(mdhd[12:]))
	case len(mdhd) >= 32 && mdhd[0] == 1:
		f.timescale = int64(binary.BigEndian.Uint32(mdhd[20:]))
	default:
		return nil, errors.New("mp4seek: bad mdhd")
	}
	if f.timescale <= 0 {
		return nil, errors.New("mp4seek: no timescale")
	}
	if edts := trak.child("edts"); edts != nil && edts.child("elst") != nil {
		f.editStart = editStart(edts.child("elst").payload)
	}
	if err := f.readTables(); err != nil {
		return nil, err
	}
	return f, nil
}

// editStart is the media time of the first edit that plays media, or 0.
func editStart(b []byte) int64 {
	if len(b) < 8 {
		return 0
	}
	v, n := b[0], int(binary.BigEndian.Uint32(b[4:]))
	b = b[8:]
	for range n {
		var t int64
		switch {
		case v == 0 && len(b) >= 12:
			t, b = int64(int32(binary.BigEndian.Uint32(b[4:]))), b[12:]
		case v == 1 && len(b) >= 20:
			t, b = int64(binary.BigEndian.Uint64(b[8:])), b[20:]
		default:
			return 0
		}
		if t >= 0 {
			return t
		}
	}
	return 0
}

//nolint:gocognit,funlen // a format walk with one branch per box, frame or chunk type; split up it reads worse
func (f *file) readTables() error {
	be := binary.BigEndian
	table := func(typ string, entry int) ([]byte, int, error) {
		b := f.stbl.child(typ)
		if b == nil {
			return nil, 0, fmt.Errorf("mp4seek: no %s box", typ)
		}
		p := b.payload
		if len(p) < 8 {
			return nil, 0, fmt.Errorf("mp4seek: short %s box", typ)
		}
		n := int(be.Uint32(p[4:]))
		if n < 0 || len(p)-8 < n*entry {
			return nil, 0, fmt.Errorf("mp4seek: short %s box", typ)
		}
		return p[8:], n, nil
	}

	p, n, err := table("stts", 8)
	if err != nil {
		return err
	}
	for i := range n {
		f.stts = append(f.stts, [2]int64{int64(be.Uint32(p[8*i:])), int64(be.Uint32(p[8*i+4:]))})
	}

	stsz := f.stbl.child("stsz")
	if stsz == nil || len(stsz.payload) < 12 {
		return errors.New("mp4seek: no stsz box")
	}
	f.fixedSize = int64(be.Uint32(stsz.payload[4:]))
	f.sampleN = int64(be.Uint32(stsz.payload[8:]))
	if f.fixedSize == 0 {
		if int64(len(stsz.payload)-12) < 4*f.sampleN {
			return errors.New("mp4seek: short stsz box")
		}
		f.sizes = make([]int64, f.sampleN)
		for i := range f.sizes {
			f.sizes[i] = int64(be.Uint32(stsz.payload[12+4*i:]))
		}
	}
	var timed int64
	for _, e := range f.stts {
		timed += e[0]
	}
	if timed != f.sampleN || f.sampleN == 0 {
		return fmt.Errorf("%w: %d timed samples of %d", ErrUnsupported, timed, f.sampleN)
	}

	if f.stbl.child("co64") != nil {
		p, n, err = table("co64", 8)
		f.co64 = true
	} else {
		p, n, err = table("stco", 4)
	}
	if err != nil {
		return err
	}
	for i := range n {
		if f.co64 {
			f.offsets = append(f.offsets, int64(be.Uint64(p[8*i:])))
		} else {
			f.offsets = append(f.offsets, int64(be.Uint32(p[4*i:])))
		}
	}

	p, n, err = table("stsc", 12)
	if err != nil {
		return err
	}
	chunks := len(f.offsets)
	f.chunkN = make([]int64, chunks)
	f.chunkDesc = make([]uint32, chunks)
	for i := range n {
		first := int(be.Uint32(p[12*i:])) - 1
		last := chunks
		if i+1 < n {
			last = int(be.Uint32(p[12*(i+1):])) - 1
		}
		if first < 0 || last > chunks || first >= last {
			return errors.New("mp4seek: bad stsc box")
		}
		for c := first; c < last; c++ {
			f.chunkN[c] = int64(be.Uint32(p[12*i+4:]))
			f.chunkDesc[c] = be.Uint32(p[12*i+8:])
		}
	}
	f.chunkFirst = make([]int64, chunks)
	var s int64
	for c := range chunks {
		f.chunkFirst[c] = s
		s += f.chunkN[c]
	}
	if s != f.sampleN {
		return fmt.Errorf("%w: chunks hold %d samples of %d", ErrUnsupported, s, f.sampleN)
	}
	return nil
}

func (f *file) samples() int64 { return f.sampleN }

func (f *file) size(i int64) int64 {
	if f.fixedSize > 0 {
		return f.fixedSize
	}
	return f.sizes[i]
}

// sampleAt is the sample playing at media time t.
func (f *file) sampleAt(t int64) int64 {
	var s, at int64
	for _, e := range f.stts {
		if e[1] > 0 && t < at+e[0]*e[1] {
			return min(s+max(0, t-at)/e[1], f.sampleN-1)
		}
		s += e[0]
		at += e[0] * e[1]
	}
	return f.sampleN - 1
}

// mediaTime is when sample k starts, in the media timescale.
func (f *file) mediaTime(k int64) int64 {
	var s, at int64
	for _, e := range f.stts {
		if k < s+e[0] {
			return at + (k-s)*e[1]
		}
		s += e[0]
		at += e[0] * e[1]
	}
	return at
}

// position is the playback time of sample k, after the edit list's start.
func (f *file) position(k int64) time.Duration {
	t := max(0, f.mediaTime(k)-f.editStart)
	return time.Duration(float64(t) / float64(f.timescale) * float64(time.Second))
}

//nolint:gocognit,funlen // a format walk with one branch per box, frame or chunk type; split up it reads worse
func (f *file) header(k int64) ([]byte, int64, int64, error) {
	be := binary.BigEndian
	// The chunk holding k, entered at k.
	c := len(f.chunkFirst) - 1
	for c > 0 && f.chunkFirst[c] > k {
		c--
	}
	cut := f.offsets[c]
	for i := f.chunkFirst[c]; i < k; i++ {
		cut += f.size(i)
	}
	var mdat topBox
	for _, m := range f.mdat {
		if cut >= m.off+m.hdr && cut < m.off+m.total {
			mdat = m
		}
	}
	if mdat.total == 0 {
		return nil, 0, 0, fmt.Errorf("%w: audio outside mdat", ErrUnsupported)
	}
	end := mdat.off + mdat.total
	chunkEnd := f.offsets[c]
	for s := f.chunkFirst[c]; s < f.chunkFirst[c]+f.chunkN[c]; s++ {
		chunkEnd += f.size(s)
	}
	if chunkEnd > end {
		return nil, 0, 0, fmt.Errorf("%w: audio past the end of its mdat", ErrUnsupported)
	}
	offsets := []int64{cut}
	counts := []int64{f.chunkN[c] - (k - f.chunkFirst[c])}
	descs := []uint32{f.chunkDesc[c]}
	for i := c + 1; i < len(f.offsets); i++ {
		n := int64(0)
		for s := f.chunkFirst[i]; s < f.chunkFirst[i]+f.chunkN[i]; s++ {
			n += f.size(s)
		}
		if f.offsets[i] < cut || f.offsets[i]+n > end {
			return nil, 0, 0, fmt.Errorf("%w: chunks out of order or past the end of their mdat", ErrUnsupported)
		}
		offsets = append(offsets, f.offsets[i])
		counts = append(counts, f.chunkN[i])
		descs = append(descs, f.chunkDesc[i])
	}

	// stts from k on.
	var stts []byte
	var entries uint32
	skip := k
	for _, e := range f.stts {
		n := e[0]
		if skip >= n {
			skip -= n
			continue
		}
		n -= skip
		skip = 0
		stts = be.AppendUint32(stts, uint32(n))
		stts = be.AppendUint32(stts, uint32(e[1]))
		entries++
	}
	f.stbl.child("stts").payload = append(be.AppendUint32(be.AppendUint32(nil, 0), entries), stts...)

	// stsz from k on.
	stsz := be.AppendUint32(nil, 0)
	stsz = be.AppendUint32(stsz, uint32(f.fixedSize))
	stsz = be.AppendUint32(stsz, uint32(f.sampleN-k))
	if f.fixedSize == 0 {
		for _, s := range f.sizes[k:] {
			stsz = be.AppendUint32(stsz, uint32(s))
		}
	}
	f.stbl.child("stsz").payload = stsz

	// stsc, run-length encoded again.
	var stsc []byte
	entries = 0
	for i := range counts {
		if i > 0 && counts[i] == counts[i-1] && descs[i] == descs[i-1] {
			continue
		}
		stsc = be.AppendUint32(stsc, uint32(i+1))
		stsc = be.AppendUint32(stsc, uint32(counts[i]))
		stsc = be.AppendUint32(stsc, descs[i])
		entries++
	}
	f.stbl.child("stsc").payload = append(be.AppendUint32(be.AppendUint32(nil, 0), entries), stsc...)

	// Tables that number samples from the start no longer apply; nor does the
	// edit list, whose encoder delay was at the start.
	for _, t := range []string{"sbgp", "sgpd", "sdtp", "subs"} {
		f.stbl.remove(t)
	}
	trak := f.moov.child("trak")
	trak.remove("edts")

	// Durations: what is left.
	left := f.mediaTime(f.sampleN) - f.mediaTime(k)
	setDuration(f.moov.child("trak").child("mdia").child("mdhd"), left, 1)
	if mvhd := f.moov.child("mvhd"); mvhd != nil {
		ts := movieTimescale(mvhd.payload)
		d := int64(math.Round(float64(left) / float64(f.timescale) * float64(ts)))
		setDuration(mvhd, d, 0)
		if tkhd := trak.child("tkhd"); tkhd != nil {
			setDuration(tkhd, d, 2)
		}
	}

	// The chunk offsets move with the cut. Their width does not depend on their
	// values, so the head's length is known before they are.
	co64 := f.co64
	for {
		hdrLen := int64(8)
		if 8+end-cut > math.MaxUint32 {
			hdrLen = 16
		}
		f.stbl.remove("stco")
		f.stbl.remove("co64")
		table := &box{typ: "stco"}
		if co64 {
			table.typ = "co64"
		}
		width := 4
		if co64 {
			width = 8
		}
		table.payload = make([]byte, 8+width*len(offsets))
		be.PutUint32(table.payload[4:], uint32(len(offsets)))
		f.stbl.children = append(f.stbl.children, table)
		dataStart := int64(len(f.ftyp)) + int64(len(f.moov.bytes())) + hdrLen
		delta := dataStart - cut
		overflow := false
		for i, o := range offsets {
			n := o + delta
			if co64 {
				be.PutUint64(table.payload[8+8*i:], uint64(n))
			} else if n > math.MaxUint32 {
				overflow = true
				break
			} else {
				be.PutUint32(table.payload[8+4*i:], uint32(n))
			}
		}
		if overflow {
			co64 = true
			continue
		}
		var head bytes.Buffer
		head.Write(f.ftyp)
		head.Write(f.moov.bytes())
		if hdrLen == 8 {
			_ = binary.Write(&head, be, uint32(8+end-cut))
			head.WriteString("mdat")
		} else {
			_ = binary.Write(&head, be, uint32(1))
			head.WriteString("mdat")
			_ = binary.Write(&head, be, uint64(16+end-cut))
		}
		return head.Bytes(), cut, end, nil
	}
}

func movieTimescale(p []byte) int64 {
	switch {
	case len(p) >= 20 && p[0] == 0:
		return int64(binary.BigEndian.Uint32(p[12:]))
	case len(p) >= 28 && p[0] == 1:
		return int64(binary.BigEndian.Uint32(p[20:]))
	}
	return 1
}

// setDuration writes d into the duration field of an mvhd (kind 0), mdhd (1) or
// tkhd (2) box.
func setDuration(b *box, d int64, kind int) {
	p := b.payload
	if len(p) < 4 {
		return
	}
	v1 := p[0] == 1
	var off int
	switch {
	case kind == 2 && v1:
		off = 28
	case kind == 2:
		off = 20
	case v1:
		off = 24
	default:
		off = 16
	}
	if v1 {
		if len(p) >= off+8 {
			binary.BigEndian.PutUint64(p[off:], uint64(d))
		}
	} else if len(p) >= off+4 {
		binary.BigEndian.PutUint32(p[off:], uint32(min(d, math.MaxUint32)))
	}
}

func readAt(r io.ReadSeeker, off int64, n int) ([]byte, error) {
	if _, err := r.Seek(off, io.SeekStart); err != nil {
		return nil, err
	}
	b := make([]byte, n)
	k, err := io.ReadFull(r, b)
	return b[:k], err
}
