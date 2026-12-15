package oggseek

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// ffmpeg runs ffmpeg with args, failing the test on an error.
func ffmpeg(t *testing.T, args ...string) []byte {
	t.Helper()
	cmd := exec.Command("ffmpeg", append([]string{"-nostdin", "-v", "error", "-y"}, args...)...)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("ffmpeg %v: %v\n%s", args, err, out)
	}
	return out
}

// duration is how long the audio in path plays, decoding it all.
func duration(t *testing.T, path string) time.Duration {
	t.Helper()
	pcm := ffmpeg(t, "-i", path, "-f", "s16le", "-ac", "1", "-ar", "48000", "-")
	return time.Duration(float64(len(pcm)/2) / 48000 * float64(time.Second))
}

func TestOffset(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "noise.ogg")
	ffmpeg(t, "-f", "lavfi", "-i", "anoisesrc=d=20:c=pink:r=48000:a=0.3", "-ac", "2",
		"-c:a", "vorbis", "-strict", "-2", path)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	size := int64(len(data))
	whole := duration(t, path)

	for _, target := range []time.Duration{0, 1500 * time.Millisecond, 7 * time.Second, 12345 * time.Millisecond, 19 * time.Second, time.Hour} {
		p, err := Offset(bytes.NewReader(data), size, target)
		if err != nil {
			t.Fatalf("at %v: %v", target, err)
		}
		if p.HeaderEnd <= 0 || string(data[p.HeaderEnd:p.HeaderEnd+4]) != "OggS" {
			t.Fatalf("at %v: header ends at %d, not at a page", target, p.HeaderEnd)
		}
		if string(data[p.Offset:p.Offset+4]) != "OggS" || data[p.Offset+5]&1 != 0 {
			t.Errorf("at %v: offset %d is not a page that starts a packet", target, p.Offset)
		}
		// ffmpeg's own encoder writes pages of about a second.
		if p.At > target || (target < whole && p.At < target-1200*time.Millisecond) {
			t.Errorf("at %v: starts at %v", target, p.At)
		}
		if target == 0 && (p.Offset != p.HeaderEnd || p.At != 0) {
			t.Errorf("at 0: %+v", p)
		}

		// The header pages and the pages from the offset on decode, for as long as
		// the rest of the file plays.
		splice := filepath.Join(dir, "splice.ogg")
		b := append(append([]byte(nil), data[:p.HeaderEnd]...), data[p.Offset:]...)
		if err := os.WriteFile(splice, b, 0o600); err != nil {
			t.Fatal(err)
		}
		ffmpeg(t, "-xerror", "-i", splice, "-f", "null", "-")
		if got, want := duration(t, splice), whole-p.At; (got - want).Abs() > 50*time.Millisecond {
			t.Errorf("at %v: the rest plays %v, want %v", target, got, want)
		}
	}

	if _, err := Offset(
		bytes.NewReader([]byte("fLaC not ogg at all, but long enough")),
		36,
		time.Second,
	); !errors.Is(
		err,
		ErrNotVorbis,
	) {
		t.Errorf("not Ogg: %v", err)
	}
	opus := filepath.Join(dir, "a.opus")
	ffmpeg(t, "-f", "lavfi", "-i", "sine=d=1", "-c:a", "libopus", opus)
	if b, err := os.ReadFile(opus); err == nil {
		if _, err := Offset(bytes.NewReader(b), int64(len(b)), time.Second); !errors.Is(err, ErrNotVorbis) {
			t.Errorf("opus: %v", err)
		}
	}
}
