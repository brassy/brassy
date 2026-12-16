package artwork

import "testing"

func TestPath(t *testing.T) {
	if got := Path(8, "", 600); got != "/art/8?size=600" {
		t.Errorf("without version = %q", got)
	}
	if got := Path(8, "abc123", 600); got != "/art/8?size=600&v=abc123" {
		t.Errorf("with version = %q", got)
	}
}
