// Package meta reads tags and technical information from audio files.
//
// The parsers are written from the public format specifications (FLAC format
// description, Ogg/Vorbis/Opus RFCs and specs, the ID3v2 informal standards,
// ISO/IEC 14496-12/14 and the QuickTime metadata documentation, and the RIFF/WAVE
// and AIFF specifications).
package meta

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"

	"github.com/brassy/brassy/internal/zipfs"
)

// ErrUnsupported is returned for files whose format is not recognised.
var ErrUnsupported = errors.New("unsupported format")

// Picture is an embedded image.
type Picture struct {
	MIME string
	Type int // ID3/FLAC picture type; 3 is the front cover
	Data []byte
}

// Info is everything the scanner learns from one file.
type Info struct {
	Title        string
	Album        string
	Artists      []string
	AlbumArtists []string
	Composers    []string
	Conductors   []string
	Genres       []string
	TrackNo      int
	TrackTotal   int
	DiscNo       int
	DiscTotal    int
	Year         int
	OriginalYear int
	Compilation  bool

	MBAlbumID        string // MusicBrainz release id
	MBReleaseGroupID string
	MBTrackID        string // MusicBrainz recording id
	MBArtistID       string
	MBAlbumArtistID  string

	RGTrackGain *float64
	RGTrackPeak *float64
	RGAlbumGain *float64
	RGAlbumPeak *float64

	Lyrics string

	Codec      string // flac, mp3, aac, alac, pcm, vorbis, opus
	Container  string // flac, mp3, mp4, wav, aiff, ogg
	MIME       string
	Duration   time.Duration
	SampleRate int
	BitDepth   int
	Channels   int
	Bitrate    int // kbps
	Lossless   bool

	Picture *Picture
}

// Extensions lists the file extensions (lower case, without the dot) that ReadFile parses.
var Extensions = map[string]bool{
	"flac": true,
	"mp3":  true,
	"m4a":  true,
	"mp4":  true,
	"m4b":  true,
	"wav":  true,
	"aiff": true,
	"aif":  true,
	"aifc": true,
	"ogg":  true,
	"oga":  true,
	"opus": true,
}

// Supported reports whether path has an extension ReadFile can parse.
func Supported(path string) bool {
	return Extensions[strings.ToLower(strings.TrimPrefix(filepath.Ext(path), "."))]
}

// ReadFile parses path, which may name a file inside a zip archive (see zipfs).
// Tag errors are tolerated where possible; an error is returned only when the file
// cannot be identified or its audio headers are unreadable.
func ReadFile(path string) (*Info, error) {
	f, err := zipfs.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return Read(f, f.Size())
}

// Read parses an audio stream of the given size, detecting the format from its content.
func Read(r io.ReadSeeker, size int64) (*Info, error) {
	head := make([]byte, 12)
	n, _ := io.ReadFull(r, head)
	head = head[:n]
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	var (
		info *Info
		err  error
	)
	switch {
	case hasPrefix(head, "fLaC"):
		info, err = readFLAC(r, size)
	case hasPrefix(head, "OggS"):
		info, err = readOgg(r, size)
	case hasPrefix(head, "RIFF") && len(head) >= 12 && string(head[8:12]) == "WAVE":
		info, err = readWAV(r, size)
	case hasPrefix(head, "FORM") && len(head) >= 12 && (string(head[8:12]) == "AIFF" || string(head[8:12]) == "AIFC"):
		info, err = readAIFF(r, size)
	case len(head) >= 8 && string(head[4:8]) == "ftyp":
		info, err = readMP4(r, size)
	case hasPrefix(head, "ID3"):
		// ID3v2 is used in front of MP3 and, rarely, FLAC.
		info, err = readID3Prefixed(r, size)
	case len(head) >= 2 && head[0] == 0xFF && head[1]&0xE0 == 0xE0:
		info, err = readMP3(r, size)
	default:
		return nil, ErrUnsupported
	}
	if err != nil {
		return nil, err
	}
	if info.Bitrate == 0 && info.Duration > 0 {
		info.Bitrate = int(float64(size*8) / info.Duration.Seconds() / 1000)
	}
	return info, nil
}

func hasPrefix(b []byte, s string) bool { return len(b) >= len(s) && string(b[:len(s)]) == s }

// tagSet is a case-insensitive multimap of tag names (Vorbis comment style) to values.
type tagSet map[string][]string

// add stores a tag value in NFC, so that "ż" written precomposed and as "z" plus a
// combining dot (common from macOS taggers) compare equal everywhere downstream.
func (t tagSet) add(key, value string) {
	value = strings.TrimRight(value, "\x00")
	value = norm.NFC.String(strings.TrimSpace(value))
	if value == "" {
		return
	}
	key = strings.ToUpper(strings.TrimSpace(key))
	if alias, ok := keyAliases[key]; ok {
		key = alias
	}
	t[key] = append(t[key], value)
}

func (t tagSet) first(key string) string {
	if v := t[key]; len(v) > 0 {
		return v[0]
	}
	return ""
}

// keyAliases maps alternative tag names (from TXXX/freeform atoms and common
// tagger conventions) to the Vorbis comment names used internally.
var keyAliases = map[string]string{
	"ALBUM ARTIST":                 "ALBUMARTIST",
	"ALBUM_ARTIST":                 "ALBUMARTIST",
	"MUSICBRAINZ ALBUM ID":         "MUSICBRAINZ_ALBUMID",
	"MUSICBRAINZ_ALBUM_ID":         "MUSICBRAINZ_ALBUMID",
	"MUSICBRAINZ RELEASE GROUP ID": "MUSICBRAINZ_RELEASEGROUPID",
	"MUSICBRAINZ TRACK ID":         "MUSICBRAINZ_TRACKID",
	"MUSICBRAINZ_RECORDING_ID":     "MUSICBRAINZ_TRACKID",
	"MUSICBRAINZ ARTIST ID":        "MUSICBRAINZ_ARTISTID",
	"MUSICBRAINZ ALBUM ARTIST ID":  "MUSICBRAINZ_ALBUMARTISTID",
	"ORIGINALYEAR":                 "ORIGINALDATE",
	"ORIGINAL YEAR":                "ORIGINALDATE",
	"YEAR":                         "DATE",
	"TRACK":                        "TRACKNUMBER",
	"DISC":                         "DISCNUMBER",
	"DISK":                         "DISCNUMBER",
	"TOTALTRACKS":                  "TRACKTOTAL",
	"TOTALDISCS":                   "DISCTOTAL",
	"UNSYNCEDLYRICS":               "LYRICS",
}

// apply copies the tag set into info.
func (t tagSet) apply(info *Info) {
	info.Title = t.first("TITLE")
	info.Album = t.first("ALBUM")
	info.Artists = splitMulti(t["ARTIST"])
	info.AlbumArtists = splitMulti(t["ALBUMARTIST"])
	info.Composers = splitMulti(t["COMPOSER"])
	info.Conductors = splitMulti(t["CONDUCTOR"])
	info.Genres = dedupe(splitMulti(t["GENRE"]))
	info.TrackNo, info.TrackTotal = parsePair(t.first("TRACKNUMBER"))
	if n := atoi(t.first("TRACKTOTAL")); n > 0 {
		info.TrackTotal = n
	}
	info.DiscNo, info.DiscTotal = parsePair(t.first("DISCNUMBER"))
	if n := atoi(t.first("DISCTOTAL")); n > 0 {
		info.DiscTotal = n
	}
	info.Year = parseYear(t.first("DATE"))
	info.OriginalYear = parseYear(t.first("ORIGINALDATE"))
	switch strings.ToLower(t.first("COMPILATION")) {
	case "1", "true", "yes":
		info.Compilation = true
	}
	info.MBAlbumID = t.first("MUSICBRAINZ_ALBUMID")
	info.MBReleaseGroupID = t.first("MUSICBRAINZ_RELEASEGROUPID")
	info.MBTrackID = t.first("MUSICBRAINZ_TRACKID")
	info.MBArtistID = t.first("MUSICBRAINZ_ARTISTID")
	info.MBAlbumArtistID = t.first("MUSICBRAINZ_ALBUMARTISTID")
	info.RGTrackGain = parseGain(t.first("REPLAYGAIN_TRACK_GAIN"))
	info.RGTrackPeak = parseGain(t.first("REPLAYGAIN_TRACK_PEAK"))
	info.RGAlbumGain = parseGain(t.first("REPLAYGAIN_ALBUM_GAIN"))
	info.RGAlbumPeak = parseGain(t.first("REPLAYGAIN_ALBUM_PEAK"))
	info.Lyrics = t.first("LYRICS")
}

// splitMulti flattens multi-valued tags. Values are split on NUL (ID3v2.4) only;
// splitting on separators like "/" or " & " is the scanner's job and configurable.
func splitMulti(vals []string) []string {
	var out []string
	for _, v := range vals {
		for p := range strings.SplitSeq(v, "\x00") {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
	}
	return out
}

func dedupe(vals []string) []string {
	seen := map[string]bool{}
	out := vals[:0]
	for _, v := range vals {
		k := strings.ToLower(v)
		if !seen[k] {
			seen[k] = true
			out = append(out, v)
		}
	}
	return out
}

func atoi(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}

// parsePair parses "3", "3/12" or "03 of 12".
func parsePair(s string) (int, int) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, 0
	}
	a, b, _ := strings.Cut(s, "/")
	return leadingInt(a), leadingInt(b)
}

func leadingInt(s string) int {
	s = strings.TrimSpace(s)
	end := 0
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	n, _ := strconv.Atoi(s[:end])
	return n
}

// parseYear extracts the year from "1999", "1999-05-01" or "1999-05".
func parseYear(s string) int {
	s = strings.TrimSpace(s)
	if len(s) < 4 {
		return 0
	}
	y := leadingInt(s[:4])
	if y < 1000 || y > 9999 {
		return 0
	}
	return y
}

// parseGain parses "-6.50 dB" or "0.988".
func parseGain(s string) *float64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(s, "dB"), "db"))
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return nil
	}
	return &f
}

// pickPicture keeps the front cover if there is one, otherwise the first picture.
func pickPicture(cur, p *Picture) *Picture {
	if p == nil || len(p.Data) == 0 {
		return cur
	}
	if p.MIME == "" || p.MIME == "image/jpg" {
		p.MIME = sniffImage(p.Data)
	}
	if cur == nil || (cur.Type != 3 && p.Type == 3) {
		return p
	}
	return cur
}

func sniffImage(b []byte) string {
	switch {
	case len(b) > 3 && b[0] == 0xFF && b[1] == 0xD8:
		return "image/jpeg"
	case len(b) > 8 && string(b[1:4]) == "PNG":
		return "image/png"
	case len(b) > 12 && string(b[0:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return "image/webp"
	case len(b) > 3 && string(b[0:3]) == "GIF":
		return "image/gif"
	}
	return "application/octet-stream"
}

func durationFromSamples(samples uint64, rate int) time.Duration {
	if rate <= 0 {
		return 0
	}
	sec := samples / uint64(rate)
	rem := samples % uint64(rate)
	return time.Duration(sec)*time.Second + time.Duration(rem)*time.Second/time.Duration(rate)
}

// readAt reads exactly n bytes at offset off.
func readAt(r io.ReadSeeker, off int64, n int) ([]byte, error) {
	if _, err := r.Seek(off, io.SeekStart); err != nil {
		return nil, err
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		return nil, fmt.Errorf("read %d bytes at %d: %w", n, off, err)
	}
	return b, nil
}

// maxTagBytes bounds how much tag data is read into memory for one block/frame/atom.
const maxTagBytes = 64 << 20
