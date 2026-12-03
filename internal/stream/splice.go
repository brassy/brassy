package stream

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"strconv"

	"github.com/tallica/music-server/internal/mp4seek"
)

// spliceRequest asks for a stream that starts mid-file but still decodes, for
// players that seek by restarting the stream:
//
//   - head=<n>&from=<offset>: the file's first n bytes (the Ogg Vorbis header
//     pages), then the file from offset on;
//   - mp4sample=<n>: an M4A file's head rebuilt to start at sample n, then the
//     file's audio from that sample on.
type spliceRequest struct {
	head, from int64
	mp4Sample  int64
	mp4        bool
}

// parseSplice reads the splice parameters; none means the whole file.
func parseSplice(q url.Values) (*spliceRequest, error) {
	if s := q.Get("mp4sample"); s != "" {
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil || n < 0 {
			return nil, errors.New("mp4sample must be a sample number")
		}
		return &spliceRequest{mp4: true, mp4Sample: n}, nil
	}
	hs, fs := q.Get("head"), q.Get("from")
	if hs == "" && fs == "" {
		return nil, nil
	}
	head, err1 := strconv.ParseInt(hs, 10, 64)
	from, err2 := strconv.ParseInt(fs, 10, 64)
	if err1 != nil || err2 != nil || head <= 0 || from < head {
		return nil, errors.New("head and from must be byte offsets, with 0 < head <= from")
	}
	return &spliceRequest{head: head, from: from}, nil
}

// errRange is returned for a splice that does not fit the file.
var errRange = errors.New("the splice does not fit the file")

// open builds the spliced body over the file r of size bytes.
func (q *spliceRequest) open(r io.ReadSeeker, size int64) (*splice, error) {
	if q.mp4 {
		head, from, end, err := mp4seek.Header(r, size, q.mp4Sample)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", errRange, err)
		}
		return &splice{prefix: head, from: from, end: end, r: r, at: -1}, nil
	}
	if q.from > size {
		return nil, errRange
	}
	head := make([]byte, q.head)
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	if _, err := io.ReadFull(r, head); err != nil {
		return nil, fmt.Errorf("%w: %w", errRange, err)
	}
	return &splice{prefix: head, filePrefix: true, from: q.from, end: size, r: r, at: -1}, nil
}

// splice serves prefix followed by the file's bytes [from, end), as one seekable
// body.
type splice struct {
	prefix []byte
	// filePrefix is set when prefix is the file's own first bytes (Ogg header
	// pages), not a head built for the stream (M4A).
	filePrefix bool
	from, end  int64

	r   io.ReadSeeker
	pos int64 // in the spliced body
	at  int64 // r's offset, or -1 when unknown
}

func (s *splice) len() int64 { return int64(len(s.prefix)) + s.end - s.from }

// fileOffset maps an offset in the spliced body to one in the file. The file's own
// first bytes map to themselves; a built head maps to from, since none of the
// file's bytes have gone out while it is sent.
func (s *splice) fileOffset(off int64) int64 {
	n := int64(len(s.prefix))
	switch {
	case off >= n:
		return s.from + off - n
	case s.filePrefix:
		return off
	}
	return s.from
}

func (s *splice) Seek(off int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		off += s.pos
	case io.SeekEnd:
		off += s.len()
	}
	if off < 0 {
		return 0, errors.New("stream: seek before the start")
	}
	s.pos = off
	return off, nil
}

func (s *splice) Read(p []byte) (int, error) {
	if s.pos >= s.len() {
		return 0, io.EOF
	}
	if n := int64(len(s.prefix)); s.pos < n {
		k := copy(p, s.prefix[s.pos:])
		s.pos += int64(k)
		return k, nil
	}
	file := s.fileOffset(s.pos)
	if file != s.at {
		if _, err := s.r.Seek(file, io.SeekStart); err != nil {
			s.at = -1
			return 0, err
		}
		s.at = file
	}
	if left := s.len() - s.pos; int64(len(p)) > left {
		p = p[:left]
	}
	n, err := s.r.Read(p)
	s.pos += int64(n)
	s.at += int64(n)
	if errors.Is(err, io.EOF) && s.pos < s.len() {
		err = io.ErrUnexpectedEOF
	}
	return n, err
}
