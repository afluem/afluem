// Package apikeys creates the keys that authenticate POST /v1/emails. A
// key is afl_<prefix>_<secret>; the instance keeps the prefix to find the
// key and the SHA-256 of the whole key to check it.
package apikeys

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/store"
)

// ErrName means the name is empty or longer than 64 characters.
var ErrName = errors.New("apikeys: name must be 1 to 64 characters")

var prefixEncoding = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)

// Create stores a new key named name and returns it with the whole key,
// which is never available again.
func Create(ctx context.Context, q *store.Queries, name string, now time.Time) (store.ApiKey, string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 64 {
		return store.ApiKey{}, "", ErrName
	}
	id := make([]byte, 5)
	secret := make([]byte, 32)
	if _, err := rand.Read(id); err != nil {
		return store.ApiKey{}, "", err
	}
	if _, err := rand.Read(secret); err != nil {
		return store.ApiKey{}, "", err
	}
	prefix := "afl_" + prefixEncoding.EncodeToString(id)
	key := prefix + "_" + base64.RawURLEncoding.EncodeToString(secret)
	row, err := q.InsertAPIKey(ctx, store.InsertAPIKeyParams{Name: name, Prefix: prefix, SecretHash: Hash(key), At: pgtype.Timestamptz{Time: now, Valid: true}})
	if err != nil {
		return store.ApiKey{}, "", err
	}
	return row, key, nil
}

// Hash is what the instance stores for a key. The secret holds 256
// random bits, so a fast hash is enough: there is nothing to guess.
func Hash(key string) []byte {
	h := sha256.Sum256([]byte(key))
	return h[:]
}
