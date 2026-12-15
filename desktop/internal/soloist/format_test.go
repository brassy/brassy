package soloist

import (
	"strings"
	"testing"
	"time"
)

// logLine prefixes msg with a header like Soloist's, trimmed as logWriter trims lines.
func logLine(msg string) string {
	return "12:00:00.000 I [f:123   ]     " + msg
}

func feedAll(p *formatParser, lines ...string) []Format {
	var out []Format
	for _, l := range lines {
		if f, ok := p.feed(logLine(l)); ok {
			out = append(out, f)
		}
	}
	return out
}

func TestFormatParser(t *testing.T) {
	for _, tc := range []struct {
		name  string
		lines []string
		want  []Format
	}{
		{
			name:  "lossless",
			lines: []string{"codec: flac", "bitrate: 700000 bits/s", "sample rate: 44100 Hz", "sample format: 32-bit-float-pcm"},
			want:  []Format{{Codec: "flac", Bitrate: 700000, SampleRate: 44100}},
		},
		{
			name:  "lossy",
			lines: []string{"codec: vorbis", "bitrate: 160000 bits/s", "sample rate: 44100 Hz"},
			want:  []Format{{Codec: "vorbis", Bitrate: 160000, SampleRate: 44100}},
		},
		{
			name: "other lines in between",
			lines: []string{
				"codec: vorbis", "vorbis_info.bitrate_nominal: 160000", "bitrate: 160000 bits/s",
				"FileStreamer file average bitrate: 158000", "sample rate: 44100 Hz",
			},
			want: []Format{{Codec: "vorbis", Bitrate: 160000, SampleRate: 44100}},
		},
		{
			name:  "two streams",
			lines: []string{"codec: flac", "bitrate: 700000 bits/s", "sample rate: 44100 Hz", "codec: vorbis", "bitrate: 160000 bits/s", "sample rate: 44100 Hz"},
			want:  []Format{{Codec: "flac", Bitrate: 700000, SampleRate: 44100}, {Codec: "vorbis", Bitrate: 160000, SampleRate: 44100}},
		},
		{
			name:  "a new codec line restarts the block",
			lines: []string{"codec: flac", "bitrate: 700000 bits/s", "codec: vorbis", "sample rate: 44100 Hz", "bitrate: 160000 bits/s"},
			want:  []Format{{Codec: "vorbis", Bitrate: 160000, SampleRate: 44100}},
		},
		{
			name:  "incomplete block",
			lines: []string{"codec: flac", "bitrate: 700000 bits/s", "sample format: 32-bit-float-pcm"},
		},
		{
			name:  "no codec line",
			lines: []string{"bitrate: 700000 bits/s", "sample rate: 44100 Hz"},
		},
		{
			name:  "lines that only look alike",
			lines: []string{"codec: flac", "FileStreamer file average bitrate: 700000", "vorbis_info.bitrate_nominal: 160000", "sample rate: 44100 Hz", "bitrate: 0 bits/s", "bitrate: fast bits/s"},
		},
		{
			name:  "many other lines in between",
			lines: append(append([]string{"codec: flac"}, repeat("decoding", 50)...), "bitrate: 700000 bits/s", "sample rate: 44100 Hz"),
			want:  []Format{{Codec: "flac", Bitrate: 700000, SampleRate: 44100}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var p formatParser
			got := feedAll(&p, tc.lines...)
			if len(got) != len(tc.want) {
				t.Fatalf("formats = %+v, want %+v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Errorf("format %d = %+v, want %+v", i, got[i], tc.want[i])
				}
			}
		})
	}
}

func TestFormatParserNamesTrack(t *testing.T) {
	var p formatParser
	got := feedAll(&p,
		"codec: flac", "bitrate: 1400000 bits/s", "sample rate: 44100 Hz",
		"timeline_conductor: spotify:track:t1 no playable video",
		"FileStreamer file average bitrate: 1550226",
		"codec: flac", "bitrate: 1400000 bits/s", "sample rate: 44100 Hz",
		// A resume reopens the named track's stream, with no timeline_conductor line of its own.
		"codec: vorbis", "bitrate: 160000 bits/s", "sample rate: 44100 Hz",
		"timeline_conductor: spotify:track:t2",
		"codec: flac", "bitrate: 1400000 bits/s", "sample rate: 44100 Hz",
	)
	want := []string{"", "spotify:track:t1", "spotify:track:t1", "spotify:track:t2"}
	if len(got) != len(want) {
		t.Fatalf("formats = %+v, want %d", got, len(want))
	}
	for i, f := range got {
		if f.uri != want[i] {
			t.Errorf("format %d names %q, want %q", i, f.uri, want[i])
		}
	}
}

func repeat(s string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = s
	}
	return out
}

func TestLogWriterPassesFormats(t *testing.T) {
	var got []Format
	w := &logWriter{onFormat: func(f Format) { got = append(got, f) }}
	_, _ = w.Write([]byte(logLine("codec: flac\n") + logLine("bitrate: 700000 bits/s\n")))
	_, _ = w.Write([]byte(logLine("sample rate: 44100 Hz\n")))
	if len(got) != 1 || got[0] != (Format{Codec: "flac", Bitrate: 700000, SampleRate: 44100}) {
		t.Errorf("formats = %+v", got)
	}
}

// Soloist colours its log: each line ends with a colour reset, which must not hide the format.
func TestLogWriterIgnoresColourCodes(t *testing.T) {
	var got []Format
	w := &logWriter{onFormat: func(f Format) { got = append(got, f) }}
	for _, l := range []string{"codec: vorbis", "bitrate: 160000 bits/s", "sample rate: 44100 Hz"} {
		_, _ = w.Write([]byte(logLine(l) + "\x1b[0m\n"))
	}
	if len(got) != 1 || got[0] != (Format{Codec: "vorbis", Bitrate: 160000, SampleRate: 44100}) {
		t.Errorf("formats = %+v", got)
	}
	if strings.Contains(w.lastLine(), "\x1b") {
		t.Errorf("last line keeps an escape code: %q", w.lastLine())
	}
}

func TestFormatFollowsTrack(t *testing.T) {
	anchor := time.UnixMilli(1_000_000)
	track := func(uri string) *Entity { return &Entity{URI: uri} }
	flac := Format{Codec: "flac", Bitrate: 700000, SampleRate: 44100}
	vorbis := Format{Codec: "vorbis", Bitrate: 160000, SampleRate: 44100}
	format := func(s *state) *Format { return s.snapshot(anchor).Format }

	var s state
	// A stream logged before the first track arrives is that track's.
	s.setFormat(flac, anchor)
	s.apply(
		Event{Type: EvPlaybackState, Status: "playing", Item: track("spotify:track:t1")},
		anchor.Add(10*time.Second),
	)
	if f := format(&s); f == nil || *f != flac {
		t.Fatalf("format on the first track = %+v, want %+v", f, flac)
	}

	// The same track again keeps it.
	s.apply(Event{Type: EvTrackChanged, Item: track("spotify:track:t1")}, anchor.Add(time.Minute))
	if f := format(&s); f == nil || *f != flac {
		t.Errorf("format after the same track = %+v, want %+v", f, flac)
	}

	// A skip whose stream is logged just before its track_changed keeps that stream.
	s.setFormat(vorbis, anchor.Add(2*time.Minute))
	s.apply(Event{Type: EvTrackChanged, Item: track("spotify:track:t2")}, anchor.Add(2*time.Minute+time.Second))
	if f := format(&s); f == nil || *f != vorbis {
		t.Errorf("format after a skip logged first = %+v, want %+v", f, vorbis)
	}

	// A track change long after the last stream clears it until the next one is logged.
	s.apply(Event{Type: EvTrackChanged, Item: track("spotify:track:t3")}, anchor.Add(5*time.Minute))
	if f := format(&s); f != nil {
		t.Errorf("format after a change without a stream = %+v, want nil", f)
	}
	s.setFormat(flac, anchor.Add(5*time.Minute))
	if f := format(&s); f == nil || *f != flac {
		t.Errorf("format logged after the change = %+v, want %+v", f, flac)
	}

	// The snapshot holds a copy.
	snap := s.snapshot(anchor)
	snap.Format.Codec = "changed"
	if f := format(&s); f.Codec != "flac" {
		t.Errorf("snapshot shares its format: %+v", f)
	}

	// Nothing loaded clears it, and so does a logout.
	s.apply(Event{Type: EvPlaybackState, Status: "idle"}, anchor.Add(5*time.Minute))
	if f := format(&s); f != nil {
		t.Errorf("format with nothing loaded = %+v, want nil", f)
	}
	s.setFormat(flac, anchor.Add(6*time.Minute))
	s.apply(Event{Type: EvAuthState, LoggedIn: new(false)}, anchor.Add(6*time.Minute))
	if f := format(&s); f != nil {
		t.Errorf("format after a logout = %+v, want nil", f)
	}
}

func TestFormatOfNextTrack(t *testing.T) {
	anchor := time.UnixMilli(1_000_000)
	track := func(uri string) Event { return Event{Type: EvTrackChanged, Item: &Entity{URI: uri}} }
	named := func(codec, uri string) Format {
		return Format{Codec: codec, Bitrate: 1400000, SampleRate: 44100, uri: uri}
	}
	format := func(s *state) *Format { return s.snapshot(anchor).Format }
	is := func(f *Format, codec string) bool { return f != nil && f.Codec == codec }

	var s state
	s.apply(track("spotify:track:t1"), anchor)
	s.setFormat(named("flac", "spotify:track:t1"), anchor)
	if f := format(&s); !is(f, "flac") {
		t.Fatalf("format of the playing track = %+v, want flac", f)
	}

	// Gapless: the next track's stream opens 3 s before the change (seen 3.005 s), and waits.
	s.setFormat(named("vorbis", "spotify:track:t2"), anchor.Add(4*time.Minute))
	if f := format(&s); !is(f, "flac") {
		t.Errorf("format before the change = %+v, want the playing track's flac", f)
	}
	s.apply(track("spotify:track:t2"), anchor.Add(4*time.Minute+3005*time.Millisecond))
	if f := format(&s); !is(f, "vorbis") {
		t.Errorf("format after the automatic change = %+v, want vorbis", f)
	}

	// A skip past the track whose stream was opened drops it.
	s.setFormat(named("flac", "spotify:track:t3"), anchor.Add(8*time.Minute))
	s.apply(track("spotify:track:t4"), anchor.Add(8*time.Minute+time.Second))
	if f := format(&s); f != nil {
		t.Errorf("format after skipping the opened track = %+v, want nil", f)
	}
	s.apply(track("spotify:track:t3"), anchor.Add(9*time.Minute))
	if f := format(&s); f != nil {
		t.Errorf("format of a track whose stream was dropped = %+v, want nil", f)
	}

	// A skip whose stream comes after its track_changed shows at once.
	s.setFormat(named("flac", "spotify:track:t3"), anchor.Add(9*time.Minute+time.Second))
	if f := format(&s); !is(f, "flac") {
		t.Errorf("format logged after the change = %+v, want flac", f)
	}

	// A named format for another track is cleared by a change, however recent.
	s.setFormat(named("vorbis", "spotify:track:t5"), anchor.Add(10*time.Minute))
	s.apply(track("spotify:track:t6"), anchor.Add(10*time.Minute))
	if f := format(&s); f != nil {
		t.Errorf("format after a change to an unnamed track = %+v, want nil", f)
	}
}

// testClient returns a client without a connection, for the runner's hand-over of formats.
func testClient(now time.Time) *Client {
	return &Client{now: func() time.Time { return now }, done: make(chan struct{})}
}

func TestRunnerHandsFormatToNextClient(t *testing.T) {
	flac := Format{Codec: "flac", Bitrate: 700000, SampleRate: 44100}
	track := func(uri string) Event { return Event{Type: EvTrackChanged, Item: &Entity{URI: uri}} }
	now := time.Now()

	// Logged before a client connects: the client gets it with the time it was logged, so a
	// later track change still clears it.
	r := NewRunner(Config{})
	r.setFormat(flac)
	r.formatAt = now.Add(-time.Minute)
	c := testClient(now)
	r.setClient(c)
	c.state.apply(track("spotify:track:t1"), now)
	if f := c.Snapshot().Format; f == nil || *f != flac {
		t.Fatalf("format on the first track = %+v, want %+v", f, flac)
	}
	c.state.apply(track("spotify:track:t2"), now)
	if f := c.Snapshot().Format; f != nil {
		t.Errorf("format after a track change a minute after the log = %+v, want nil", f)
	}

	// Kept across a redial, with the time it was logged.
	c.setFormat(flac, now.Add(-time.Minute))
	r.setClient(nil)
	c = testClient(now)
	r.setClient(c)
	c.state.apply(track("spotify:track:t2"), now)
	if f := c.Snapshot().Format; f == nil || *f != flac {
		t.Errorf("format after a redial = %+v, want %+v", f, flac)
	}
	c.state.apply(track("spotify:track:t3"), now)
	if f := c.Snapshot().Format; f != nil {
		t.Errorf("format after a redial and a track change = %+v, want nil", f)
	}
	c.setFormat(flac, now)

	// A clear on one client holds for the next.
	c.state.apply(Event{Type: EvAuthState, LoggedIn: new(false)}, now)
	r.setClient(nil)
	c = testClient(now)
	r.setClient(c)
	if f := c.Snapshot().Format; f != nil {
		t.Errorf("format after a sign-out and a redial = %+v, want nil", f)
	}
}
