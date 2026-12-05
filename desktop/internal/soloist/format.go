package soloist

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Format is the audio format of a stream Soloist opened.
type Format struct {
	// Codec is as Soloist names it, lower case: "flac" or "vorbis".
	Codec string `json:"codec"`
	// Bitrate is in bits per second.
	Bitrate    int `json:"bitrate"`
	SampleRate int `json:"sampleRate"`
	// uri is the track the stream is for, when the log named it.
	uri string
}

const (
	// formatGrace is how long before a track change a logged format still counts as the new
	// track's: Soloist logs a skipped-to track's stream in the same second as its track_changed,
	// in either order.
	formatGrace = 3 * time.Second
)

// Soloist's verbose log (-v) describes each stream it opens in a block of indented lines, after
// its own timestamp and thread header:
//
//	codec: flac
//	bitrate: 700000 bits/s
//	sample rate: 44100 Hz
//	sample format: 32-bit-float-pcm
//
// Just before the block, a line names the track the stream is for:
//
//	timeline_conductor: spotify:track:<id> no playable video
//
// For gapless playback, Soloist opens the next track's stream about 3 s before the current one
// ends, so the track a block names may not be the one playing yet.
//
// The format is undocumented, seen in Soloist 2.0.0.1; a line that doesn't match changes nothing.
var (
	conductorLine = regexp.MustCompile(`(?:^|\s)timeline_conductor: (spotify:[a-z]+:[A-Za-z0-9]+)(?:\s|$)`)
	codecLine     = regexp.MustCompile(`(?:^|\s)codec: ([A-Za-z0-9_.-]+)$`)
	bitrateLine   = regexp.MustCompile(`(?:^|\s)bitrate: (\d+) bits/s$`)
	rateLine      = regexp.MustCompile(`(?:^|\s)sample rate: (\d+) Hz$`)
	// ansiCSI is a terminal escape sequence, such as the colour reset Soloist ends its lines with.
	ansiCSI = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)
)

// stripANSI removes terminal escape sequences from a log line.
func stripANSI(s string) string {
	if !strings.Contains(s, "\x1b") {
		return s
	}
	return ansiCSI.ReplaceAllString(s, "")
}

// formatParser reads Soloist's log lines, one at a time, for the format blocks in them.
type formatParser struct {
	cur  Format
	open bool
	// uri is the track the last timeline_conductor line named.
	uri string
}

// feed reads one line, and returns the format once a block has its codec, bitrate and sample
// rate.
func (p *formatParser) feed(line string) (Format, bool) {
	if m := conductorLine.FindStringSubmatch(line); m != nil {
		p.uri = m[1]
		return Format{}, false
	}
	if m := codecLine.FindStringSubmatch(line); m != nil {
		p.cur, p.open = Format{Codec: strings.ToLower(m[1]), uri: p.uri}, true
		return Format{}, false
	}
	if !p.open {
		return Format{}, false
	}
	if n, ok := match(bitrateLine, line); ok {
		p.cur.Bitrate = n
	} else if n, ok := match(rateLine, line); ok {
		p.cur.SampleRate = n
	} else {
		return Format{}, false
	}
	if p.cur.Bitrate == 0 || p.cur.SampleRate == 0 {
		return Format{}, false
	}
	p.open = false
	return p.cur, true
}

// match returns re's number in line, when it matches and the number is positive.
func match(re *regexp.Regexp, line string) (int, bool) {
	m := re.FindStringSubmatch(line)
	if m == nil {
		return 0, false
	}
	n, err := strconv.Atoi(m[1])
	return n, err == nil && n > 0
}
