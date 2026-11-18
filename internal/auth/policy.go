package auth

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/binary"
	"encoding/hex"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Limits for usernames and passwords, counted in characters after NFC normalization.
const (
	MaxUsernameLen = 64
	MinPasswordLen = 8
	MaxPasswordLen = 1024
)

// PolicyError explains why a username or password was refused. Its message is meant for users.
type PolicyError struct{ Msg string }

func (e *PolicyError) Error() string { return e.Msg }

// NormalizeUsername returns the NFC form of name, or a PolicyError if it is not a valid username:
// 1–64 characters, no control characters, and no spaces at either end.
func NormalizeUsername(name string) (string, error) {
	if !utf8.ValidString(name) {
		return "", &PolicyError{"The username is not valid UTF-8."}
	}
	name = norm.NFC.String(name)
	n := utf8.RuneCountInString(name)
	switch {
	case n == 0:
		return "", &PolicyError{"The username is empty."}
	case n > MaxUsernameLen:
		return "", &PolicyError{"The username is longer than 64 characters."}
	case strings.TrimSpace(name) != name:
		return "", &PolicyError{"The username starts or ends with a space."}
	case strings.ContainsFunc(name, unicode.IsControl):
		return "", &PolicyError{"The username contains a control character."}
	}
	return name, nil
}

// NormalizePassword returns the NFC form of password, which is what gets hashed, so the same
// password typed on different keyboards or systems matches.
func NormalizePassword(password string) string { return norm.NFC.String(password) }

// CheckPassword returns a PolicyError if password may not be used for the account username.
// Both are normalized first.
func CheckPassword(username, password string) error {
	if !utf8.ValidString(password) {
		return &PolicyError{"The password is not valid UTF-8."}
	}
	password = NormalizePassword(password)
	n := utf8.RuneCountInString(password)
	switch {
	case n < MinPasswordLen:
		return &PolicyError{"The password is shorter than 8 characters."}
	case n > MaxPasswordLen:
		return &PolicyError{"The password is longer than 1024 characters."}
	}
	lower := strings.ToLower(password)
	if lower == strings.ToLower(norm.NFC.String(username)) {
		return &PolicyError{"The password is the same as the username."}
	}
	if isCommonPassword(lower) {
		return &PolicyError{"The password is one of the most common passwords. Choose another one."}
	}
	return nil
}

//go:embed common_passwords.txt
var commonPasswordsFile []byte

var commonPasswords = sync.OnceValue(func() map[uint64]struct{} {
	m := make(map[uint64]struct{}, 2500)
	sc := bufio.NewScanner(bytes.NewReader(commonPasswordsFile))
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 || line[0] == '#' {
			continue
		}
		var b [8]byte
		if n, err := hex.Decode(b[:], line); err == nil && n == 8 {
			m[binary.BigEndian.Uint64(b[:])] = struct{}{}
		}
	}
	return m
})

// isCommonPassword reports whether lower, a lowercased NFC password, is on the common list.
func isCommonPassword(lower string) bool {
	sum := sha256.Sum256([]byte(lower))
	_, ok := commonPasswords()[binary.BigEndian.Uint64(sum[:8])]
	return ok
}
