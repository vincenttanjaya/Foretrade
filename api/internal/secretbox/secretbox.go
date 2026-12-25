// Package secretbox seals what the server must keep but never show (provider
// keys, sign-ins, bot tokens, the push key) with AES-256-GCM under SECRET_KEY:
// nonce‖ciphertext, bound to its place by the caller's additional data.
package secretbox

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"errors"
)

// ErrNoKey refuses to store a secret without SECRET_KEY; the text is shown to the admin.
var ErrNoKey = errors.New("SECRET_KEY is not set: add 64 hex characters (openssl rand -hex 32) to .env and restart")

// Box seals under one key.
// ponytail: no key version prefix; GCM itself tells which of two keys sealed a
// value, so a rotation just tries both.
type Box struct{ aead cipher.AEAD }

// New is nil when hexKey is not 32 bytes of hex: secrets then can't be saved,
// and stored ones can't be read.
func New(hexKey string) *Box {
	key, err := hex.DecodeString(hexKey)
	if err != nil || len(key) != 32 {
		return nil
	}
	block, _ := aes.NewCipher(key) // a 32-byte key never fails
	aead, _ := cipher.NewGCM(block)
	return &Box{aead}
}

func (b *Box) Seal(plain []byte, aad string) ([]byte, error) {
	if b == nil {
		return nil, ErrNoKey
	}
	nonce := make([]byte, b.aead.NonceSize())
	rand.Read(nonce)
	return b.aead.Seal(nonce, nonce, plain, []byte(aad)), nil
}

func (b *Box) Open(sealed []byte, aad string) ([]byte, error) {
	if b == nil {
		return nil, ErrNoKey
	}
	n := b.aead.NonceSize()
	if len(sealed) < n {
		return nil, errors.New("sealed secret too short")
	}
	return b.aead.Open(nil, sealed[:n], sealed[n:], []byte(aad))
}

// Keys are SECRET_KEY and the key it replaced (SECRET_KEY_PREVIOUS); either may be nil.
type Keys struct{ Current, Previous *Box }

// Ready reports whether a secret can be saved.
func (k Keys) Ready() bool { return k.Current != nil }

// Seal seals under the current key.
func (k Keys) Seal(plain []byte, aad string) ([]byte, error) { return k.Current.Seal(plain, aad) }

// Open tries the current key, then the previous one; stale reports that only
// the previous key opened it, so it is due to be sealed again.
func (k Keys) Open(sealed []byte, aad string) (plain []byte, stale bool, err error) {
	if plain, err = k.Current.Open(sealed, aad); err == nil || k.Previous == nil {
		return plain, false, err
	}
	if old, perr := k.Previous.Open(sealed, aad); perr == nil {
		return old, true, nil
	}
	return nil, false, err
}
