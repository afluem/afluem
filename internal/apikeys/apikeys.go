// Package apikeys creates the keys that authenticate POST /v1/emails, SMTP
// submission and the provider-compatible APIs under /compat. A key is
// afl_<prefix>_<secret>; the instance keeps the prefix to find the key and
// the SHA-256 of the whole key to check it.
package apikeys

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/store"
)

// ErrName means the name is empty or longer than 64 characters.
var ErrName = errors.New("apikeys: name must be 1 to 64 characters")

// ErrPermission means the permission is neither SendingAccess nor
// FullAccess.
var ErrPermission = errors.New("apikeys: permission must be sending_access or full_access")

// Permissions of a key. A sending key only sends mail; a full key also
// calls the management endpoints of the compatible APIs, as the person
// who created it.
const (
	SendingAccess = "sending_access"
	FullAccess    = "full_access"
)

// New is a key to create.
type New struct {
	Name string
	// Owner is the user who creates the key, invalid for none.
	Owner pgtype.UUID
	// MessagesPerHour is the hourly limit, nil for none.
	MessagesPerHour *int32
	// Permission is SendingAccess or FullAccess; empty is SendingAccess.
	Permission string
}

var prefixEncoding = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)

// Create stores the key n and returns it with the whole key, which is
// never available again.
func Create(ctx context.Context, db store.DBTX, n New, now time.Time) (store.ApiKey, string, error) {
	name := strings.TrimSpace(n.Name)
	if name == "" || len([]rune(name)) > 64 {
		return store.ApiKey{}, "", ErrName
	}
	permission := n.Permission
	if permission == "" {
		permission = SendingAccess
	}
	if permission != SendingAccess && permission != FullAccess {
		return store.ApiKey{}, "", ErrPermission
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
	row, err := store.New(db).InsertAPIKey(ctx, store.InsertAPIKeyParams{
		Name: name, Prefix: prefix, SecretHash: Hash(key), At: pgtype.Timestamptz{Time: now, Valid: true}, CreatedBy: n.Owner, MessagesPerHour: n.MessagesPerHour, Permission: permission,
	})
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

// ErrUnauthorized means the Authorization header holds no active key.
var ErrUnauthorized = errors.New("apikeys: send an active API key as Authorization: Bearer <key>")

var keyShape = regexp.MustCompile(`^(afl_[a-z2-7]{8})_[A-Za-z0-9_-]{43}$`)

// Authenticate returns the active key the Authorization header carries
// and records its use, to the minute.
func Authenticate(ctx context.Context, db store.DBTX, header string, now time.Time) (store.ApiKey, error) {
	scheme, key, ok := strings.Cut(strings.TrimSpace(header), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return store.ApiKey{}, ErrUnauthorized
	}
	return Verify(ctx, db, strings.TrimSpace(key), now)
}

// Verify returns the active key that key is and records its use, to the
// minute.
func Verify(ctx context.Context, db store.DBTX, key string, now time.Time) (store.ApiKey, error) {
	m := keyShape.FindStringSubmatch(key)
	if m == nil {
		return store.ApiKey{}, ErrUnauthorized
	}
	q := store.New(db)
	row, err := q.GetActiveAPIKeyByPrefix(ctx, m[1])
	if errors.Is(err, pgx.ErrNoRows) {
		return store.ApiKey{}, ErrUnauthorized
	}
	if err != nil {
		return store.ApiKey{}, err
	}
	if subtle.ConstantTimeCompare(Hash(key), row.SecretHash) != 1 {
		return store.ApiKey{}, ErrUnauthorized
	}
	if err := q.TouchAPIKey(ctx, store.TouchAPIKeyParams{ID: row.ID, At: pgtype.Timestamptz{Time: now, Valid: true}}); err != nil {
		return store.ApiKey{}, err
	}
	return row, nil
}
