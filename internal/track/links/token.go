// Package links signs the tracked links and the open pixel of a message
// and rewrites its HTML to carry them: what the delivery node does to each
// recipient's message and what the track role checks on each request.
package links

import (
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"net/url"

	"github.com/google/uuid"

	"github.com/afluem/afluem/internal/secrets"
)

// keyLabel is the HKDF info of the tracking key, so it never equals the
// key that seals values in the database or any other key derived from
// AFLUEM_SECRET_KEY.
const keyLabel = "afluem tracking links v1"

// MaxURL is the longest target a tracked link carries. A link to a longer
// address stays as it is: the token holds the whole target in base64, so
// the redirect needs no database, and a 1400-byte target makes a tracked
// link of about 1950 characters plus the tracking host, under the 2000
// that mail clients and browsers keep whole.
const MaxURL = 1400

// macSize is the length of the truncated HMAC-SHA256 that signs a token,
// 128 bits.
const macSize = 16

// header is the kind and the key id that open every token.
const header = 2

const (
	kindOpen  byte = 1
	kindClick byte = 2
)

// ErrToken means a token is malformed, of the other kind, or not signed
// with a key of this instance's keyring.
var ErrToken = errors.New("links: the token is not one this instance signed")

type signer struct {
	id  byte
	mac []byte
}

// Keys signs the tokens of tracked links and open pixels with a key
// derived by HKDF-SHA256 from the current key of AFLUEM_SECRET_KEY, and
// checks them with the key of any key in the ring, named by the key id
// each token carries, so links in mail sent before a rotation still work.
type Keys struct {
	ring []signer
}

// NewKeys derives the tracking keys from the AFLUEM_SECRET_KEY keyring.
func NewKeys(ring string) (*Keys, error) {
	masters, err := secrets.ParseRing(ring)
	if err != nil {
		return nil, err
	}
	k := &Keys{}
	for _, master := range masters {
		key, err := hkdf.Key(sha256.New, master, nil, keyLabel, 32)
		if err != nil {
			return nil, fmt.Errorf("links: derive the key: %w", err)
		}
		k.ring = append(k.ring, signer{id: secrets.KeyID(master), mac: key})
	}
	return k, nil
}

// Click is what a click token carries: the queue row of the message, the
// position of the link in its HTML part and the target.
type Click struct {
	QueueID uuid.UUID
	Link    int
	URL     string
}

func (k *Keys) sign(kind byte, payload []byte) string {
	key := k.ring[0]
	p := make([]byte, 0, header+len(payload)+sha256.Size)
	p = append(append(p, kind, key.id), payload...)
	m := hmac.New(sha256.New, key.mac)
	m.Write(p)
	return base64.RawURLEncoding.EncodeToString(m.Sum(p)[:len(p)+macSize])
}

func (k *Keys) open(token string, kind byte) ([]byte, error) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) < header+16+macSize || raw[0] != kind {
		return nil, ErrToken
	}
	signed, sum := raw[:len(raw)-macSize], raw[len(raw)-macSize:]
	for _, key := range k.ring {
		if key.id != raw[1] {
			continue
		}
		m := hmac.New(sha256.New, key.mac)
		m.Write(signed)
		if hmac.Equal(m.Sum(nil)[:macSize], sum) {
			return signed[header:], nil
		}
	}
	return nil, ErrToken
}

// OpenToken is the token of the open pixel of the message in queue row id.
func (k *Keys) OpenToken(id uuid.UUID) string {
	return k.sign(kindOpen, id[:])
}

// ParseOpen returns the queue row an open token names.
func (k *Keys) ParseOpen(token string) (uuid.UUID, error) {
	p, err := k.open(token, kindOpen)
	if err != nil || len(p) != 16 {
		return uuid.UUID{}, ErrToken
	}
	return uuid.UUID(p), nil
}

// ClickToken is the token of a tracked link: the queue row, the link's
// position and its target, signed, so the redirect reads nothing else.
func (k *Keys) ClickToken(c Click) string {
	p := make([]byte, 0, 16+binary.MaxVarintLen32+len(c.URL))
	p = append(p, c.QueueID[:]...)
	p = binary.AppendUvarint(p, uint64(max(c.Link, 0))) //nolint:gosec // G115: not negative
	p = append(p, c.URL...)
	return k.sign(kindClick, p)
}

// ParseClick returns what a click token carries; its target is always an
// http or https URL, since only those are signed.
func (k *Keys) ParseClick(token string) (Click, error) {
	p, err := k.open(token, kindClick)
	if err != nil {
		return Click{}, err
	}
	var c Click
	copy(c.QueueID[:], p[:16])
	link, n := binary.Uvarint(p[16:])
	if n <= 0 || link > 1<<20 {
		return Click{}, ErrToken
	}
	c.Link, c.URL = int(link), string(p[16+n:])
	if !Trackable(c.URL) {
		return Click{}, ErrToken
	}
	return c, nil
}

// Trackable reports whether a link may go through the tracking host: an
// absolute http or https URL with a host, no longer than MaxURL.
func Trackable(target string) bool {
	if len(target) == 0 || len(target) > MaxURL {
		return false
	}
	u, err := url.Parse(target)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}
