// Package secrets seals values the instance keeps in its database, such
// as DKIM private keys, with AES-256-GCM under AFLUEM_SECRET_KEY, so a
// copy of the database alone does not reveal them.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
)

// version is the first byte of a sealed value: the format, so a later key
// or algorithm can be told apart.
const version byte = 1

// ErrNoKey means AFLUEM_SECRET_KEY is not set.
var ErrNoKey = errors.New("secrets: AFLUEM_SECRET_KEY is not set")

// Box seals and opens values under one key.
type Box struct {
	aead cipher.AEAD
}

// ParseKey reads a base64 key of 32 bytes, such as the output of
// openssl rand -base64 32.
func ParseKey(b64 string) ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(key) != 32 {
		return nil, errors.New("secrets: the key must be 32 bytes in base64, such as the output of openssl rand -base64 32")
	}
	return key, nil
}

// New returns a Box for a base64 key, or nil and no error when b64 is
// empty: the instance then refuses what needs a secret.
func New(b64 string) (*Box, error) {
	if b64 == "" {
		return nil, nil
	}
	key, err := ParseKey(b64)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead}, nil
}

// Seal encrypts plain; label binds it to where it is stored, such as the
// domain name, so a value copied to another row does not open.
func (b *Box) Seal(plain []byte, label string) ([]byte, error) {
	if b == nil {
		return nil, ErrNoKey
	}
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("secrets: nonce: %w", err)
	}
	out := make([]byte, 0, 1+len(nonce)+len(plain)+b.aead.Overhead())
	out = append(append(out, version), nonce...)
	return b.aead.Seal(out, nonce, plain, []byte(label)), nil
}

// Open decrypts a value Seal returned for the same label.
func (b *Box) Open(sealed []byte, label string) ([]byte, error) {
	if b == nil {
		return nil, ErrNoKey
	}
	n := b.aead.NonceSize()
	if len(sealed) < 1+n || sealed[0] != version {
		return nil, errors.New("secrets: not a sealed value of this version")
	}
	plain, err := b.aead.Open(nil, sealed[1:1+n], sealed[1+n:], []byte(label))
	if err != nil {
		return nil, errors.New("secrets: the value does not open with this key and label")
	}
	return plain, nil
}
