package mp4seek

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// ffmpeg runs ffmpeg with args and returns its output, failing the test on an error.
func ffmpeg(t *testing.T, args ...string) []byte {
	t.Helper()
	cmd := exec.Command("ffmpeg", append([]string{"-nostdin", "-v", "error", "-y"}, args...)...)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("ffmpeg %v: %v", args, err)
	}
	return out
}

// duration is how long the audio in path plays, decoding it all.
func duration(t *testing.T, path string) time.Duration {
	t.Helper()
	pcm := ffmpeg(t, "-xerror", "-i", path, "-map", "0:a", "-f", "s16le", "-ac", "1", "-ar", "48000", "-")
	return time.Duration(float64(len(pcm)/2) / 48000 * float64(time.Second))
}

func TestHeader(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	noise := []string{"-f", "lavfi", "-i", "anoisesrc=d=20:c=pink:r=48000:a=0.3", "-ac", "2"}
	cases := map[string][]string{
		"aac faststart.m4a": {"-c:a", "aac", "-b:a", "128k", "-movflags", "+faststart"},
		"aac moov last.m4a": {"-c:a", "aac", "-b:a", "128k"},
		"alac.m4a":          {"-c:a", "alac", "-movflags", "+faststart"},
		"alac 24-bit.m4a":   {"-c:a", "alac", "-sample_fmt", "s32p"},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(dir, name)
			ffmpeg(t, append(append(noise, args...), path)...)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			size := int64(len(data))
			whole := duration(t, path)
			// A frame: 1024 samples of AAC, 4096 of ALAC, at 48 kHz.
			frame := 4096 * time.Second / 48000
			for _, target := range []time.Duration{0, 1500 * time.Millisecond, 7 * time.Second, 12345 * time.Millisecond, 19 * time.Second, time.Hour} {
				p, err := Offset(bytes.NewReader(data), size, target)
				if err != nil {
					t.Fatalf("at %v: %v", target, err)
				}
				// The start is the whole file, encoder delay included (AAC has an
				// edit list that skips it).
				if target == 0 && (p.Sample != 0 || p.At != 0) {
					t.Errorf("at 0: %+v", p)
				}
				if want := name == "aac moov last.m4a" || name == "alac 24-bit.m4a"; p.MoovLast != want {
					t.Errorf("moov last: %v, want %v", p.MoovLast, want)
				}
				if p.At > target || (target < whole && p.At < target-frame) {
					t.Errorf("at %v: starts at %v (sample %d)", target, p.At, p.Sample)
				}
				head, from, end, err := Header(bytes.NewReader(data), size, p.Sample)
				if err != nil {
					t.Fatalf("at %v: %v", target, err)
				}
				if end != p.End {
					t.Errorf("at %v: Header ends at %d, Offset at %d", target, end, p.End)
				}
				// The head and the file's bytes from the cut on are a file that
				// decodes, for as long as the rest of the track plays.
				splice := filepath.Join(dir, "splice.m4a")
				if err := os.WriteFile(splice, append(head, data[from:end]...), 0o600); err != nil {
					t.Fatal(err)
				}
				// Without the edit list the encoder delay before the cut plays.
				if got, want := duration(t, splice), whole-p.At; (got - want).Abs() > frame {
					t.Errorf("at %v: the rest plays %v, want %v", target, got, want)
				}
			}
			if _, _, _, err := Header(bytes.NewReader(data), size, 1<<40); err == nil {
				t.Error("sample past the end accepted")
			}
		})
	}

	// Files with two tracks are not cut.
	two := filepath.Join(dir, "two.m4a")
	ffmpeg(t, "-f", "lavfi", "-i", "sine=d=2", "-f", "lavfi", "-i", "sine=d=2:f=880", "-map", "0", "-map", "1",
		"-c:a", "aac", two)
	if b, err := os.ReadFile(two); err == nil {
		if _, err := Offset(bytes.NewReader(b), int64(len(b)), time.Second); !errors.Is(err, ErrUnsupported) {
			t.Errorf("two tracks: %v", err)
		}
	}
	if _, err := Offset(bytes.NewReader([]byte("not an mp4 file at all")), 22, time.Second); err == nil {
		t.Error("not MP4 accepted")
	}
}

// Audio that runs past its mdat (into a second one, or a truncated file) can't be
// cut: Offset says so, rather than a seek that Header then refuses.
func TestAudioOutsideMdat(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	path := filepath.Join(t.TempDir(), "a.m4a")
	ffmpeg(t, "-f", "lavfi", "-i", "anoisesrc=d=10:c=pink:r=48000:a=0.3", "-ac", "2", "-c:a", "aac",
		"-movflags", "+faststart", path)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	f, err := parse(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	// The mdat ends halfway through the audio.
	f.mdat[0].total /= 2
	if _, err := f.offset(time.Second); !errors.Is(err, ErrUnsupported) {
		t.Errorf("audio past the mdat: %v", err)
	}
}
