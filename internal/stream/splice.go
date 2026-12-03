package stream

import (
	"errors"
	"io"
	"net/url"
	"strconv"
)

// splice serves a file's first Head bytes followed by those from From on, as one
// seekable body. A player that seeks in an Ogg Vorbis file by restarting the
// stream needs the header pages in front of the pages from the position on.
type splice struct {
	Head, From int64

	r    io.ReadSeeker
	size int64 // the file's
	pos  int64 // in the spliced body
	at   int64 // r's offset, or -1 when unknown
}

// parseSplice reads the head and from query parameters; neither means the whole file.
func parseSplice(q url.Values) (*splice, error) {
	hs, fs := q.Get("head"), q.Get("from")
	if hs == "" && fs == "" {
		return nil, nil
	}
	head, err1 := strconv.ParseInt(hs, 10, 64)
	from, err2 := strconv.ParseInt(fs, 10, 64)
	if err1 != nil || err2 != nil || head <= 0 || from < head {
		return nil, errors.New("head and from must be byte offsets, with 0 < head <= from")
	}
	return &splice{Head: head, From: from, at: -1}, nil
}

func (s *splice) len() int64 { return s.Head + s.size - s.From }

// fileOffset maps an offset in the spliced body to one in the file.
func (s *splice) fileOffset(off int64) int64 {
	if off < s.Head {
		return off
	}
	return s.From + off - s.Head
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
	file, left := s.fileOffset(s.pos), s.len()-s.pos
	if s.pos < s.Head {
		left = s.Head - s.pos
	}
	if file != s.at {
		if _, err := s.r.Seek(file, io.SeekStart); err != nil {
			s.at = -1
			return 0, err
		}
		s.at = file
	}
	if int64(len(p)) > left {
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
