package secrets

import (
	"bytes"
	"testing"
)

var (
	keyA = bytes.Repeat([]byte{1}, 32)
	keyB = bytes.Repeat([]byte{2}, 32)
	ad   = []byte("test ad")
)

func TestSealOpens(t *testing.T) {
	b, err := Seal(keyA, []byte("secret"), ad)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(b.Data, []byte("secret")) {
		t.Error("the box holds the plaintext")
	}
	got, err := Open(keyA, b, ad)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "secret" {
		t.Errorf("opened %q, want secret", got)
	}
}

func TestOpenFails(t *testing.T) {
	sealed := func() *Box {
		b, err := Seal(keyA, []byte("secret"), ad)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	tampered := sealed()
	tampered.Data[0] ^= 1
	v2 := sealed()
	v2.V = 2
	shortNonce := sealed()
	shortNonce.Nonce = shortNonce.Nonce[:4]
	for name, tc := range map[string]struct {
		key, ad []byte
		box     *Box
	}{
		"wrong key":     {keyB, ad, sealed()},
		"other ad":      {keyA, []byte("other ad"), sealed()},
		"tampered data": {keyA, ad, tampered},
		"version 2":     {keyA, ad, v2},
		"short nonce":   {keyA, ad, shortNonce},
		"no box":        {keyA, ad, nil},
		"short key":     {keyA[:16], ad, sealed()},
	} {
		if got, err := Open(tc.key, tc.box, tc.ad); err == nil {
			t.Errorf("%s: opened %q, want an error", name, got)
		}
	}
}

func TestSealUsesFreshNonces(t *testing.T) {
	a, err := Seal(keyA, []byte("secret"), ad)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Seal(keyA, []byte("secret"), ad)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(a.Nonce, b.Nonce) || bytes.Equal(a.Data, b.Data) {
		t.Error("two seals of the same plaintext are the same")
	}
}

func TestParsePlatformUUID(t *testing.T) {
	out := []byte(
		`+-o <board-id>  <class IOPlatformExpertDevice, id 0x100000000, registered, matched, active, busy 0 (0 ms), retain 30>
    {
      "IOPlatformSerialNumber" = "<serial>"
      "IOPlatformUUID" = "00000000-0000-0000-0000-000000000000"
      "manufacturer" = <"Apple Inc.">
    }
`,
	)
	got, err := parsePlatformUUID(out)
	if err != nil {
		t.Fatal(err)
	}
	if want := "00000000-0000-0000-0000-000000000000"; got != want {
		t.Errorf("uuid %q, want %q", got, want)
	}
	if got, err := parsePlatformUUID([]byte("{\n  \"IOPlatformSerialNumber\" = \"<serial>\"\n}\n")); err == nil {
		t.Errorf("no UUID: got %q, want an error", got)
	}
}
