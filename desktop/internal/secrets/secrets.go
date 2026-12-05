// Package secrets seals the desktop app's secrets with AES-256-GCM under a key tied to this Mac
// (MachineKey), so a copy of a file that holds them reveals nothing, on this Mac or another.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
)

// version is the Box format Seal writes and Open reads.
const version = 1

// Box is sealed data as it is stored: the nonce and the AES-256-GCM ciphertext, which []byte
// fields carry in JSON as base64.
type Box struct {
	V     int    `json:"v"`
	Nonce []byte `json:"nonce"`
	Data  []byte `json:"data"`
}

// Seal encrypts plaintext under key, a 32-byte key, bound to the additional data ad, with a fresh
// random nonce.
func Seal(key, plaintext, ad []byte) (*Box, error) {
	aead, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return &Box{V: version, Nonce: nonce, Data: aead.Seal(nil, nonce, plaintext, ad)}, nil
}

// Open decrypts b under key and ad. It fails on a wrong key or additional data, a changed box, or
// a box of another version.
func Open(key []byte, b *Box, ad []byte) ([]byte, error) {
	if b == nil {
		return nil, errors.New("no sealed box")
	}
	if b.V != version {
		return nil, fmt.Errorf("sealed box version %d, want %d", b.V, version)
	}
	aead, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	if len(b.Nonce) != aead.NonceSize() {
		return nil, fmt.Errorf("sealed box nonce of %d bytes, want %d", len(b.Nonce), aead.NonceSize())
	}
	return aead.Open(nil, b.Nonce, b.Data, ad)
}

func newGCM(key []byte) (cipher.AEAD, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("key of %d bytes, want 32", len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
