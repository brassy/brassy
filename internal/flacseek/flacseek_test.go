package flacseek

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

type packet struct {
	pos int64
	at  time.Duration
}

// packets lists a FLAC file's frames as ffprobe sees them: byte position and time.
func packets(t *testing.T, path string) []packet {
	t.Helper()
	out, err := exec.Command("ffprobe", "-v", "error", "-select_streams", "a", "-show_entries", "packet=pts_time,pos",
		"-of", "csv=p=0", path).Output()
	if err != nil {
		t.Fatalf("ffprobe: %v", err)
	}
	var ps []packet
	for line := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
		f := strings.Split(line, ",")
		if len(f) < 2 {
			continue
		}
		sec, err1 := strconv.ParseFloat(f[0], 64)
		pos, err2 := strconv.ParseInt(f[1], 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		ps = append(ps, packet{pos: pos, at: time.Duration(sec * float64(time.Second))})
	}
	return ps
}

func TestOffset(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	cases := map[string][]string{
		// Noise compresses unevenly, so the bitrate varies like music.
		"fixed.flac": {"-f", "lavfi", "-i", "anoisesrc=d=30:c=pink:r=44100:a=0.3", "-ac", "2", "-c:a", "flac"},
		"hires.flac": {
			"-f", "lavfi", "-i", "anoisesrc=d=20:c=brown:r=96000:a=0.3", "-ac", "2", "-sample_fmt", "s32",
			"-c:a", "flac", "-compression_level", "8",
		},
	}
	for name, args := range cases {
		path := filepath.Join(dir, name)
		cmd := exec.Command("ffmpeg", append(append([]string{"-nostdin", "-v", "error", "-y"}, args...), path)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("ffmpeg %s: %v\n%s", name, err, out)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		ps := packets(t, path)
		if len(ps) < 10 {
			t.Fatalf("%s: %d packets", name, len(ps))
		}
		// A stream cut at any byte continues at the start of the frame it was cut in.
		for _, cut := range []int64{ps[3].pos + 1, ps[len(ps)/2].pos, ps[len(ps)/2].pos + 777, int64(len(data)) - 5} {
			off, at, err := FrameBefore(bytes.NewReader(data), int64(len(data)), cut)
			if err != nil {
				t.Fatalf("%s before %d: %v", name, cut, err)
			}
			want := ps[0]
			for _, p := range ps {
				if p.pos <= cut {
					want = p
				}
			}
			if off != want.pos || (at-want.at).Abs() > time.Millisecond {
				t.Errorf("%s before %d: offset %d at %v, want %d at %v", name, cut, off, at, want.pos, want.at)
			}
		}
		for _, target := range []time.Duration{0, 1500 * time.Millisecond, 7 * time.Second, 12345 * time.Millisecond, 19 * time.Second} {
			off, at, err := Offset(bytes.NewReader(data), int64(len(data)), target)
			if err != nil {
				t.Fatalf("%s at %v: %v", name, target, err)
			}
			// The answer is the frame ffprobe places at or just before the target.
			want := ps[0]
			for _, p := range ps {
				if p.at <= target {
					want = p
				}
			}
			if off != want.pos || (at-want.at).Abs() > time.Millisecond {
				t.Errorf("%s at %v: offset %d at %v, want %d at %v", name, target, off, at, want.pos, want.at)
			}
		}
	}
	if _, _, err := Offset(bytes.NewReader([]byte("ID3 not flac")), 12, time.Second); !errors.Is(err, ErrNotFLAC) {
		t.Errorf("not FLAC: %v", err)
	}
}
