package version

import "testing"

func TestString(t *testing.T) {
	Version, Commit, Date = "v1.2.3", "0123456789abcdef", "2026-01-01T00:00:00Z"
	t.Cleanup(func() { Version, Commit, Date = "dev", "", "" })

	if got, want := String(), "v1.2.3 (0123456, 2026-01-01T00:00:00Z)"; got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}
}

func TestShortCommit(t *testing.T) {
	for _, tc := range []struct{ commit, want string }{
		{"", ""},
		{"abc", "abc"},
		{"0123456789abcdef", "0123456"},
	} {
		Commit = tc.commit
		if got := ShortCommit(); got != tc.want {
			t.Errorf("ShortCommit() with Commit %q = %q, want %q", tc.commit, got, tc.want)
		}
	}
	Commit = ""
}
