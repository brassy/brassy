package binread

import "testing"

func TestExtended80(t *testing.T) {
	if v := Extended80([]byte{0x40, 0x0E, 0xAC, 0x44, 0, 0, 0, 0, 0, 0}); v != 44100 {
		t.Errorf("Extended80 = %v", v)
	}
}
