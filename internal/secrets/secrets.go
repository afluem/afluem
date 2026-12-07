// Package secrets seals values the instance keeps in its database, such
// as DKIM private keys, with AES-256-GCM under AFLUEM_SECRET_KEY, so a
// copy of the database alone does not reveal them.
//
// AFLUEM_SECRET_KEY is a keyring: one key, or several separated by
// commas. The first seals and signs; every key opens and verifies, so a
// value sealed or a link signed before a rotation still works. Each
// sealed value names the key that sealed it with a one-byte key id.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

// Formats of a sealed value, its first byte. A legacy value carries no
// key id and is tried with every key; Reseal turns it into a current one.
const (
	legacy  byte = 1
	current byte = 2
)

// ErrNoKey means AFLUEM_SECRET_KEY is not set.
var ErrNoKey = errors.New("secrets: AFLUEM_SECRET_KEY is not set")

var errKey = errors.New("secrets: each key must be 32 bytes in base64, such as the output of openssl rand -base64 32")

// ParseKey reads a base64 key of 32 bytes, such as the output of
// openssl rand -base64 32.
func ParseKey(b64 string) ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil || len(key) != 32 {
		return nil, errKey
	}
	return key, nil
}

// ParseRing reads a keyring: base64 keys of 32 bytes separated by commas,
// the current key first. No two keys may share a KeyID.
func ParseRing(ring string) ([][]byte, error) {
	var keys [][]byte
	seen := map[byte]bool{}
	for part := range strings.SplitSeq(ring, ",") {
		key, err := ParseKey(part)
		if err != nil {
			return nil, err
		}
		if seen[KeyID(key)] {
			return nil, errors.New("secrets: two keys in AFLUEM_SECRET_KEY repeat or share a key id; generate another new key")
		}
		seen[KeyID(key)] = true
		keys = append(keys, key)
	}
	return keys, nil
}

// KeyID is the one-byte id of key that sealed values and signed tokens
// carry, derived from the key so it needs no configuration. ParseRing
// refuses two keys with one id.
func KeyID(key []byte) byte {
	sum := sha256.Sum256(append([]byte("afluem key id\x00"), key...))
	return sum[0]
}

type sealer struct {
	id   byte
	aead cipher.AEAD
}

// Box seals values under the current key of a keyring and opens them
// under any of its keys.
type Box struct {
	keys []sealer
}

// New returns a Box for a keyring, or nil and no error when ring is
// empty: the instance then refuses what needs a secret.
func New(ring string) (*Box, error) {
	if ring == "" {
		return nil, nil
	}
	keys, err := ParseRing(ring)
	if err != nil {
		return nil, err
	}
	b := &Box{}
	for _, key := range keys {
		block, err := aes.NewCipher(key)
		if err != nil {
			return nil, err
		}
		aead, err := cipher.NewGCM(block)
		if err != nil {
			return nil, err
		}
		b.keys = append(b.keys, sealer{id: KeyID(key), aead: aead})
	}
	return b, nil
}

// ID is the key id of the current key, which Seal writes.
func (b *Box) ID() byte { return b.keys[0].id }

// Seal encrypts plain under the current key; label binds it to where it
// is stored, such as the domain name, so a value copied to another row
// does not open.
func (b *Box) Seal(plain []byte, label string) ([]byte, error) {
	if b == nil {
		return nil, ErrNoKey
	}
	k := b.keys[0]
	nonce := make([]byte, k.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("secrets: nonce: %w", err)
	}
	out := make([]byte, 0, 2+len(nonce)+len(plain)+k.aead.Overhead())
	out = append(append(out, current, k.id), nonce...)
	return k.aead.Seal(out, nonce, plain, []byte(label)), nil
}

// Open decrypts a value Seal returned for the same label, under whichever
// key of the ring sealed it.
func (b *Box) Open(sealed []byte, label string) ([]byte, error) {
	if b == nil {
		return nil, ErrNoKey
	}
	var id byte
	var body []byte
	switch {
	case len(sealed) > 2 && sealed[0] == current:
		id, body = sealed[1], sealed[2:]
	case len(sealed) > 1 && sealed[0] == legacy:
		body = sealed[1:]
	default:
		return nil, errors.New("secrets: not a sealed value")
	}
	for _, k := range b.keys {
		n := k.aead.NonceSize()
		if (sealed[0] == current && k.id != id) || len(body) < n {
			continue
		}
		if plain, err := k.aead.Open(nil, body[:n], body[n:], []byte(label)); err == nil {
			return plain, nil
		}
	}
	return nil, errors.New("secrets: the value does not open with these keys and label")
}

// Current reports whether sealed was sealed by the current key in the
// current format, so Reseal can leave it.
func (b *Box) Current(sealed []byte) bool {
	return len(sealed) > 2 && sealed[0] == current && sealed[1] == b.ID()
}

// Reseal opens sealed with any key and seals it again with the current
// one; a value already current is returned as it is.
func (b *Box) Reseal(sealed []byte, label string) ([]byte, error) {
	if b.Current(sealed) {
		return sealed, nil
	}
	plain, err := b.Open(sealed, label)
	if err != nil {
		return nil, err
	}
	return b.Seal(plain, label)
}
