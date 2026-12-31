package meta

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"flag"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var update = flag.Bool("update", false, "rewrite golden files")

// fixture describes how ffmpeg generates one synthetic test file.
type fixture struct {
	name string
	file string
	args []string // encoder and muxer arguments (after the inputs)
	pic  bool     // attach the generated cover image
}

var commonTags = []string{
	"-metadata", "title=Tone & Noise",
	"-metadata", "artist=Test Artist",
	"-metadata", "album=Synthetic Album",
	"-metadata", "album_artist=Test Album Artist",
	"-metadata", "track=3/12",
	"-metadata", "disc=1/2",
	"-metadata", "date=2021-04-05",
	"-metadata", "genre=Test Genre",
	"-metadata", "composer=Test Composer",
}

var mbTags = []string{
	"-metadata", "MUSICBRAINZ_ALBUMID=00000000-0000-0000-0000-000000000001",
	"-metadata", "MUSICBRAINZ_TRACKID=00000000-0000-0000-0000-000000000002",
	"-metadata", "REPLAYGAIN_TRACK_GAIN=-6.50 dB",
	"-metadata", "REPLAYGAIN_ALBUM_GAIN=-7.25 dB",
}

func withTags(extra ...string) []string {
	out := append([]string{}, commonTags...)
	return append(out, extra...)
}

var fixtures = []fixture{
	{
		name: "flac_24_96", file: "a.flac", pic: true,
		args: append(withTags(mbTags...), "-c:a", "flac", "-sample_fmt", "s32", "-bits_per_raw_sample", "24"),
	},
	{
		name: "flac_16_44", file: "b.flac",
		args: append(withTags(), "-c:a", "flac", "-sample_fmt", "s16"),
	},
	{
		name: "mp3_cbr_id3v24", file: "a.mp3", pic: true,
		args: append(withTags(mbTags...), "-c:a", "libmp3lame", "-b:a", "192k", "-id3v2_version", "4"),
	},
	{
		name: "mp3_vbr_id3v23", file: "b.mp3",
		args: append(withTags(), "-c:a", "libmp3lame", "-q:a", "4", "-id3v2_version", "3"),
	},
	{
		name: "m4a_aac", file: "a.m4a", pic: true,
		args: append(withTags(), "-c:a", "aac", "-b:a", "128k"),
	},
	{
		name: "m4a_alac", file: "b.m4a",
		args: append(withTags(), "-c:a", "alac", "-sample_fmt", "s16p"),
	},
	{
		name: "wav_s16_id3", file: "a.wav",
		args: append(withTags(), "-c:a", "pcm_s16le", "-write_id3v2", "1"),
	},
	{
		name: "wav_s24_info", file: "b.wav",
		args: append(withTags(), "-c:a", "pcm_s24le"),
	},
	{
		name: "aiff_s16_id3", file: "a.aiff",
		args: append(withTags(), "-c:a", "pcm_s16be", "-write_id3v2", "1"),
	},
	{
		name: "ogg_vorbis", file: "a.ogg",
		args: append(withTags(mbTags...), "-c:a", "libvorbis", "-q:a", "3"),
	},
	{
		name: "ogg_opus", file: "a.opus",
		args: append(withTags(), "-c:a", "libopus", "-b:a", "96k"),
	},
	{
		name: "ogg_flac", file: "c.oga",
		args: append(withTags(), "-c:a", "flac", "-f", "ogg"),
	},
}

// golden is the stable subset of Info compared against testdata.
type golden struct {
	Title, Album           string
	Artists, AlbumArtists  []string
	Composers, Genres      []string
	TrackNo, TrackTotal    int
	DiscNo, DiscTotal      int
	Year                   int
	MBAlbumID, MBTrackID   string
	RGTrackGain            *float64
	RGAlbumGain            *float64
	Codec, Container, MIME string
	DurationMS             int64 // rounded to 100 ms
	SampleRate, BitDepth   int
	Channels               int
	Lossless               bool
	HasBitrate             bool
	PictureMIME            string
}

func toGolden(i *Info) golden {
	g := golden{
		Title: i.Title, Album: i.Album, Artists: i.Artists, AlbumArtists: i.AlbumArtists,
		Composers: i.Composers, Genres: i.Genres, TrackNo: i.TrackNo, TrackTotal: i.TrackTotal,
		DiscNo: i.DiscNo, DiscTotal: i.DiscTotal, Year: i.Year, MBAlbumID: i.MBAlbumID,
		MBTrackID: i.MBTrackID, RGTrackGain: i.RGTrackGain, RGAlbumGain: i.RGAlbumGain,
		Codec: i.Codec, Container: i.Container, MIME: i.MIME,
		DurationMS: (i.Duration + 50*time.Millisecond).Milliseconds() / 100 * 100,
		SampleRate: i.SampleRate, BitDepth: i.BitDepth, Channels: i.Channels,
		Lossless: i.Lossless, HasBitrate: i.Bitrate > 0,
	}
	if i.Picture != nil {
		g.PictureMIME = i.Picture.MIME
	}
	return g
}

func ffmpegOrSkip(t *testing.T) string {
	t.Helper()
	path, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed; skipping fixture-based tests")
	}
	return path
}

// requireEncoder skips the test when ffmpeg lacks the fixture's audio encoder (Homebrew's
// ffmpeg ships without libvorbis, for example). On CI a missing encoder is a failure,
// so coverage is never lost silently there.
func requireEncoder(t *testing.T, ffmpeg string, fx fixture) {
	t.Helper()
	var enc string
	for i, a := range fx.args {
		if a == "-c:a" && i+1 < len(fx.args) {
			enc = fx.args[i+1]
		}
	}
	if enc == "" {
		return
	}
	out, err := exec.Command(ffmpeg, "-hide_banner", "-h", "encoder="+enc).CombinedOutput()
	if err == nil && !bytes.Contains(out, []byte("is not recognized")) {
		return
	}
	if os.Getenv("CI") != "" {
		t.Fatalf("ffmpeg has no %s encoder", enc)
	}
	t.Skipf("ffmpeg has no %s encoder", enc)
}

func generate(t *testing.T, ffmpeg, dir string, fx fixture) string {
	t.Helper()
	rate := "44100"
	if fx.name == "flac_24_96" {
		rate = "96000"
	}
	if fx.name == "ogg_opus" {
		rate = "48000"
	}
	out := filepath.Join(dir, fx.file)
	args := []string{
		"-nostdin", "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=" + rate + ":duration=2",
	}
	if fx.pic {
		cover := filepath.Join(dir, "cover.png")
		if _, err := os.Stat(cover); err != nil {
			mk := exec.Command(ffmpeg, "-nostdin", "-loglevel", "error", "-y", "-f", "lavfi",
				"-i", "color=c=0x6d28d9:s=64x64", "-frames:v", "1", cover)
			if b, err := mk.CombinedOutput(); err != nil {
				t.Fatalf("ffmpeg cover: %v\n%s", err, b)
			}
		}
		args = append(args, "-i", cover, "-map", "0:a", "-map", "1:v", "-c:v", "copy", "-disposition:v", "attached_pic")
	}
	args = append(args, "-ac", "2")
	args = append(args, fx.args...)
	args = append(args, out)
	cmd := exec.Command(ffmpeg, args...)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg %s: %v\n%s", fx.name, err, b)
	}
	return out
}

func TestGolden(t *testing.T) {
	ffmpeg := ffmpegOrSkip(t)
	dir := t.TempDir()
	for _, fx := range fixtures {
		t.Run(fx.name, func(t *testing.T) {
			requireEncoder(t, ffmpeg, fx)
			path := generate(t, ffmpeg, dir, fx)
			info, err := ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			got, _ := json.MarshalIndent(toGolden(info), "", "  ")
			got = append(got, '\n')
			goldenPath := filepath.Join("testdata", fx.name+".golden.json")
			if *update {
				if err := os.MkdirAll("testdata", 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(goldenPath, got, 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(goldenPath)
			if err != nil {
				t.Fatalf("%v (run go test -update to create it)", err)
			}
			if !bytes.Equal(got, want) {
				t.Errorf("mismatch for %s\n--- got\n%s\n--- want\n%s", fx.name, got, want)
			}
		})
	}
}

func TestSupported(t *testing.T) {
	for p, want := range map[string]bool{"a.FLAC": true, "b.mp3": true, "c.txt": false, "d.m4a": true, "e": false} {
		if Supported(p) != want {
			t.Errorf("Supported(%q) = %v", p, !want)
		}
	}
}

func TestHelpers(t *testing.T) {
	if n, total := parsePair("03/12"); n != 3 || total != 12 {
		t.Errorf("parsePair = %d/%d", n, total)
	}
	if y := parseYear("1999-05-01"); y != 1999 {
		t.Errorf("parseYear = %d", y)
	}
	if g := parseGain("-6.50 dB"); g == nil || *g != -6.5 {
		t.Errorf("parseGain = %v", g)
	}
	got := expandID3Genre("(17)(31)")
	if len(got) != 2 || got[0] != "Rock" || got[1] != "Trance" {
		t.Errorf("expandID3Genre = %v", got)
	}
	if got := expandID3Genre("(17)Indie Rock"); len(got) != 1 || got[0] != "Indie Rock" {
		t.Errorf("expandID3Genre refinement = %v", got)
	}
	if v := extended80([]byte{0x40, 0x0E, 0xAC, 0x44, 0, 0, 0, 0, 0, 0}); v != 44100 {
		t.Errorf("extended80 = %v", v)
	}
	if s := decodeText(1, []byte{0xFF, 0xFE, 'h', 0, 'i', 0}); s != "hi" {
		t.Errorf("utf16 = %q", s)
	}
	if b := unsync([]byte{1, 0xFF, 0, 2}); !bytes.Equal(b, []byte{1, 0xFF, 2}) {
		t.Errorf("unsync = %v", b)
	}
}

func TestTagValuesAreNFC(t *testing.T) {
	tags := tagSet{}
	tags.add("ARTIST", "Dz\u0307em")     // "z" + combining dot above (NFD)
	tags.add("ALBUMARTIST", "D\u017cem") // precomposed "ż" (NFC)
	var info Info
	tags.apply(&info)
	if len(info.Artists) != 1 || len(info.AlbumArtists) != 1 || info.Artists[0] != info.AlbumArtists[0] {
		t.Fatalf("artists %q and album artists %q differ", info.Artists, info.AlbumArtists)
	}
	if info.Artists[0] != "D\u017cem" {
		t.Errorf("artist = %q, want NFC", info.Artists[0])
	}
}

func TestReadGarbage(t *testing.T) {
	if _, err := Read(bytes.NewReader([]byte("not audio at all")), 16); err == nil {
		t.Error("expected an error")
	}
	// Truncated FLAC must error, not panic.
	if _, err := Read(bytes.NewReader([]byte("fLaC\x00\x00\x00\x22")), 8); err == nil {
		t.Error("expected an error for truncated flac")
	}
}

// box builds an ISO base media box.
func box(typ string, parts ...[]byte) []byte {
	body := bytes.Join(parts, nil)
	b := binary.BigEndian.AppendUint32(nil, uint32(8+len(body)))
	return append(append(b, typ...), body...)
}

// chunk builds a RIFF chunk without the pad byte of an odd-sized body.
func chunk(id string, parts ...[]byte) []byte {
	body := bytes.Join(parts, nil)
	b := binary.LittleEndian.AppendUint32([]byte(id), uint32(len(body)))
	return append(b, body...)
}

// mediaHeader is the body of a version 0 mvhd or mdhd box: 2 s at 44100 Hz.
func mediaHeader() []byte {
	b := binary.BigEndian.AppendUint32(make([]byte, 12), 44100)
	return binary.BigEndian.AppendUint32(b, 2*44100)
}

func m4a(moov ...[]byte) []byte {
	return append(box("ftyp", []byte("M4A \x00\x00\x00\x00")), box("moov", moov...)...)
}

// aacTrack builds a trak box for stereo AAC at 44100 Hz.
func aacTrack(mdhd, esds []byte) []byte {
	entry := make([]byte, 28)
	entry[17] = 2
	binary.BigEndian.PutUint32(entry[24:], 44100<<16)
	return box("trak", box("mdia",
		box("mdhd", mdhd),
		box("hdlr", make([]byte, 8), []byte("soun")),
		box("minf", box("stbl", box("stsd", make([]byte, 8), box("mp4a", entry, box("esds", esds))))),
	))
}

func wav(chunks ...[]byte) []byte {
	pcm := []byte{1, 0, 2, 0, 0x44, 0xAC, 0, 0, 0x10, 0xB1, 2, 0, 4, 0, 16, 0} // 16-bit stereo at 44100 Hz
	return chunk("RIFF", []byte("WAVE"), chunk("fmt ", pcm), bytes.Join(chunks, nil))
}

// titled wraps an iTunes title item's data box in the boxes around it.
func titled(data []byte) []byte {
	return box("udta", box("meta", make([]byte, 4), box("ilst", box("\xa9nam", data))))
}

// hugeBox is a box whose 64-bit size overflows when added to its offset.
func hugeBox(typ string) []byte {
	b := append([]byte{0, 0, 0, 1}, typ...)
	return binary.BigEndian.AppendUint64(b, math.MaxInt64)
}

func nestedBoxes(depth int) []byte {
	b := make([]byte, 0, 8*depth)
	for i := depth; i > 0; i-- {
		b = append(binary.BigEndian.AppendUint32(b, uint32(8*i)), "mdia"...)
	}
	return b
}

// malformed are damaged files. Those with an empty err are damaged outside the audio
// headers and are still read.
var malformed = []struct {
	name string
	data []byte
	err  string
	want Info
}{
	{
		name: "odd INFO chunk without its pad byte",
		data: wav(chunk("LIST", []byte("INFO"), chunk("INAM", []byte("Odd")))),
		want: Info{Codec: "pcm", Title: "Odd"},
	},
	{
		name: "empty mvhd",
		data: m4a(box("mvhd"), aacTrack(mediaHeader(), nil)),
		err:  "short mvhd",
	},
	{
		name: "empty mdhd",
		data: m4a(box("mvhd", mediaHeader()), aacTrack(nil, nil)),
		err:  "short mdhd",
	},
	{
		name: "version 1 mdhd with the length of version 0",
		data: m4a(box("mvhd", mediaHeader()), aacTrack(append([]byte{1}, mediaHeader()[1:]...), nil)),
		err:  "short mdhd",
	},
	{
		name: "2-byte esds",
		data: m4a(box("mvhd", mediaHeader()), aacTrack(mediaHeader(), []byte{0, 0})),
		want: Info{Codec: "aac", Duration: 2 * time.Second},
	},
	{
		name: "64-bit box size near the maximum",
		data: m4a(box("mvhd", mediaHeader()), aacTrack(mediaHeader(), make([]byte, 4)), titled(hugeBox("data"))),
		want: Info{Codec: "aac", Duration: 2 * time.Second},
	},
	{
		name: "deeply nested boxes",
		data: m4a(box("trak", nestedBoxes(1000))),
		err:  "nested too deeply",
	},
}

func TestReadMalformed(t *testing.T) {
	for _, c := range malformed {
		t.Run(c.name, func(t *testing.T) {
			info, err := Read(bytes.NewReader(c.data), int64(len(c.data)))
			if c.err != "" {
				if err == nil || !strings.Contains(err.Error(), c.err) {
					t.Fatalf("info = %+v, err = %v; want an error with %q", info, err, c.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if info.Codec != c.want.Codec || info.Title != c.want.Title || info.Duration != c.want.Duration {
				t.Errorf("got %+v, want codec, title and duration of %+v", info, c.want)
			}
		})
	}
}

func FuzzRead(f *testing.F) {
	for _, c := range malformed {
		f.Add(c.data)
	}
	f.Add(m4a(box("mvhd", mediaHeader()), aacTrack(mediaHeader(), make([]byte, 32)),
		titled(box("data", []byte("\x00\x00\x00\x01\x00\x00\x00\x00Title")))))
	id3 := []byte("ID3\x04\x00\x00\x00\x00\x00\x10TIT2\x00\x00\x00\x06\x00\x00\x03Title")
	f.Add(wav(chunk("id3 ", id3), chunk("data", make([]byte, 64))))
	zeros := strings.Repeat("\x00", 64)
	for _, s := range []string{
		"FORM\x00\x00\x00\x1eAIFFCOMM\x00\x00\x00\x12\x00\x02\x00\x00\x00\x10\x00\x10\x40\x0e\xac\x44" + zeros[:6],
		"fLaC\x80\x00\x00\x22" + strings.Repeat("\x10", 34),
		"OggS\x00\x02" + zeros[:20] + "\x01\x13OpusHead\x01\x02\x00\x00\x80\xbb" + zeros[:5],
		string(id3) + "\xff\xfb\x90\x00" + zeros,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		info, err := Read(bytes.NewReader(data), int64(len(data)))
		if (info == nil) == (err == nil) {
			t.Errorf("info = %+v, err = %v; want exactly one", info, err)
		}
	})
}
