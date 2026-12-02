package auth

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestPolicy(t *testing.T) {
	for _, name := range []string{"", " alice", "bob ", "a\tb", strings.Repeat("x", 65), "\xff"} {
		if _, err := NormalizeUsername(name); err == nil {
			t.Errorf("username %q accepted", name)
		}
	}
	if n, err := NormalizeUsername("Zoé"); err != nil || n != "Zoé" {
		t.Errorf("NFC username = %q, %v", n, err)
	}
	refused := map[string]string{
		"short":                     "shorter",
		strings.Repeat("x", 1025):   "longer",
		"Alice123":                  "username", // the username, case-insensitively
		"password":                  "common",
		"Password1":                 "common",
		"\xffinvalid utf8 password": "UTF-8",
	}
	for pw, want := range refused {
		err := CheckPassword("alice123", pw)
		var pe *PolicyError
		if !errors.As(err, &pe) || !strings.Contains(pe.Msg, want) {
			t.Errorf("CheckPassword(%.20q) = %v, want %q", pw, err, want)
		}
	}
	for _, pw := range []string{"correct horse battery", "ŻółćGęślą", strings.Repeat("x", 1024)} {
		if err := CheckPassword("alice", pw); err != nil {
			t.Errorf("CheckPassword(%.20q) = %v", pw, err)
		}
	}
	if len(commonPasswords()) < 2000 {
		t.Errorf("common password list has %d entries", len(commonPasswords()))
	}
}

// gen_common_passwords.go cannot import this package, so check its copy of the constant.
func TestGeneratorMinLenInSync(t *testing.T) {
	src, err := os.ReadFile("gen_common_passwords.go")
	if err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf("const minLen = %d ", MinPasswordLen); !strings.Contains(string(src), want) {
		t.Fatalf("gen_common_passwords.go does not contain %q", want)
	}
}
