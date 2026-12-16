package subsonic

import (
	"testing"

	"github.com/brassy/brassy/internal/library"
)

func TestCoverArtIDCarriesVersion(t *testing.T) {
	id := coverArt(&library.Artwork{ID: 8, Version: "abc123def456"})
	if id != "co-8-abc123def456" {
		t.Fatalf("coverArt = %q", id)
	}
	if prefix, n, ok := parseID(id); !ok || prefix != prefixArtwork || n != 8 {
		t.Errorf("parseID(%q) = %q, %d, %v", id, prefix, n, ok)
	}
	if got := coverArt(&library.Artwork{ID: 8}); got != "co-8" {
		t.Errorf("without version = %q", got)
	}
}
