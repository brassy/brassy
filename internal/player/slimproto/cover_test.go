package slimproto

import "testing"

func TestCoverID(t *testing.T) {
	if got := CoverPath(8, "abc123def456"); got != "/music/8-abc123def456/cover.jpg" {
		t.Errorf("CoverPath = %q", got)
	}
	if got := CoverID(8, ""); got != "8" {
		t.Errorf("without version = %q", got)
	}
	for in, want := range map[string]int64{"8": 8, "8-abc123def456": 8} {
		if id, ok := ParseCoverID(in); !ok || id != want {
			t.Errorf("ParseCoverID(%q) = %d, %v", in, id, ok)
		}
	}
	for _, in := range []string{"", "x", "-abc", "0-abc"} {
		if _, ok := ParseCoverID(in); ok {
			t.Errorf("ParseCoverID(%q) accepted", in)
		}
	}
}
