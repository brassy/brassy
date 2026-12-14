// Package oggseek finds where to continue an Ogg Vorbis file to play from a given
// time.
//
// A Vorbis decoder needs the three header packets before any audio, so a stream
// that starts mid-file is sent as the header pages followed by the pages from the
// position on. Every Ogg page carries the granule position (for Vorbis, the sample
// count) at the end of its last packet, so a binary search over the pages finds
// the place. The formats are described in RFC 3533 (Ogg) and the Vorbis I
// specification.
package oggseek

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"time"
)

// ErrNotVorbis is returned for files that are not Ogg Vorbis.
var ErrNotVorbis = errors.New("oggseek: not an Ogg Vorbis file")

// Point is how to continue a file to play from a position: its header pages,
// then the pages from Offset on.
type Point struct {
	HeaderEnd int64         // the header pages are the bytes before HeaderEnd
	Offset    int64         // the page to continue from; HeaderEnd at the start
	At        time.Duration // the time the audio from Offset starts at
}

// maxPage is the largest an Ogg page can be: a 27-byte header, 255 lacing values
// and 255 segments of 255 bytes.
const maxPage = 27 + 255 + 255*255

// maxHeaders bounds how far the header packets may reach, against a file that
// never ends them; a large cover in the comment header still fits.
const maxHeaders = 16 << 20

// Offset returns where to continue the file r (of size bytes) to play from pos.
//
//nolint:gocognit,funlen // a format walk with one branch per box, frame or chunk type; split up it reads worse
func Offset(r io.ReadSeeker, size int64, pos time.Duration) (Point, error) {
	first, err := readPage(r, 0, size)
	if err != nil {
		return Point{}, err
	}
	if first.flags&2 == 0 {
		return Point{}, ErrNotVorbis
	}
	id, err := readAt(r, first.off+first.headerLen, min(30, int(first.bodyLen)))
	if err != nil || len(id) < 16 || !bytes.Equal(id[:7], []byte("\x01vorbis")) {
		return Point{}, ErrNotVorbis
	}
	rate := int64(binary.LittleEndian.Uint32(id[12:]))
	if rate <= 0 {
		return Point{}, fmt.Errorf("oggseek: bad sample rate %d", rate)
	}

	// The header packets end a page: the first audio packet starts a new one.
	var headerEnd int64
	packets := 0
	for p := first; ; {
		if p.serial != first.serial {
			return Point{}, errors.New("oggseek: interleaved streams")
		}
		packets += p.packetsEnded
		headerEnd = p.off + p.size()
		if packets >= 3 {
			break
		}
		if headerEnd >= min(size, maxHeaders) {
			return Point{}, errors.New("oggseek: headers do not end")
		}
		if p, err = readPage(r, headerEnd, size); err != nil {
			return Point{}, err
		}
	}
	start := Point{HeaderEnd: headerEnd, Offset: headerEnd}
	target := int64(pos.Seconds() * float64(rate))
	if target <= 0 {
		return start, nil
	}

	// Binary search for a page that ends at or before target.
	lo, hi := headerEnd, size
	for hi-lo > 2*maxPage {
		mid := lo + (hi-lo)/2
		p, err := nextPage(r, mid, size, first.serial)
		if err != nil || p.off >= hi {
			hi = mid
			continue
		}
		if p.granule <= target {
			lo = p.off
		} else {
			hi = mid
		}
	}

	// Walk on to the last page that starts a packet right after one ending at or
	// before target. Where a page starts mid-packet, or the page before it ends
	// none, the position there is unknown.
	prev := int64(-1)
	if lo == headerEnd {
		prev = 0
	}
	at := int64(0)
	for off := lo; off < size; {
		p, err := readPage(r, off, size)
		if errors.Is(err, io.ErrUnexpectedEOF) {
			break // a truncated last page ends the file
		}
		if err != nil {
			return Point{}, err
		}
		if p.serial == first.serial {
			if prev >= 0 && prev <= target && p.flags&1 == 0 {
				start.Offset, at = p.off, prev
			}
			if p.granule > target {
				break
			}
			prev = p.granule
		}
		off = p.off + p.size()
	}
	start.At = time.Duration(float64(at) / float64(rate) * float64(time.Second))
	return start, nil
}

// page is an Ogg page header.
type page struct {
	off          int64
	flags        byte  // 1: continues a packet; 2: first page; 4: last page
	granule      int64 // -1 when no packet ends on the page
	serial       uint32
	headerLen    int64
	bodyLen      int64
	packetsEnded int
}

func (p page) size() int64 { return p.headerLen + p.bodyLen }

// readPage reads the page header at off.
func readPage(r io.ReadSeeker, off, size int64) (page, error) {
	if off+27 > size {
		return page{}, io.ErrUnexpectedEOF
	}
	h, err := readAt(r, off, 27)
	if err != nil {
		return page{}, err
	}
	if !bytes.Equal(h[:4], []byte("OggS")) || h[4] != 0 {
		return page{}, ErrNotVorbis
	}
	n := int(h[26])
	lacing, err := readAt(r, off+27, n)
	if err != nil {
		return page{}, err
	}
	p := page{
		off: off, flags: h[5], granule: int64(binary.LittleEndian.Uint64(h[6:])),
		serial: binary.LittleEndian.Uint32(h[14:]), headerLen: int64(27 + n),
	}
	for _, l := range lacing {
		p.bodyLen += int64(l)
		if l < 255 {
			p.packetsEnded++
		}
	}
	if off+p.size() > size {
		return page{}, io.ErrUnexpectedEOF
	}
	return p, nil
}

// nextPage finds the first page of the stream serial that starts at or after off
// and ends a packet: its granule position is known.
func nextPage(r io.ReadSeeker, off, size int64, serial uint32) (page, error) {
	buf, err := readAt(r, off, int(min(2*maxPage, size-off)))
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return page{}, err
	}
	for i := 0; ; i++ {
		j := bytes.Index(buf[i:], []byte("OggS"))
		if j < 0 {
			return page{}, io.EOF
		}
		i += j
		// A capture pattern inside audio data is told apart by the header after it
		// and by the next page following where this one ends.
		p, err := readPage(r, off+int64(i), size)
		if err != nil || p.serial != serial {
			continue
		}
		if end := p.off + p.size(); end < size {
			if next, err := readPage(r, end, size); err != nil || next.serial != serial {
				continue
			}
		}
		if p.granule >= 0 {
			return p, nil
		}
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
