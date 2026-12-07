package apikeys

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/auth"
	"github.com/afluem/afluem/internal/store"
)

var (
	// ErrNotFound means no key has the id.
	ErrNotFound = errors.New("apikeys: no such API key")
	// ErrNotOwner means a member changes a key someone else created.
	ErrNotOwner = errors.New("apikeys: only the person who created the key or an admin may change it")
)

// Key is a stored key with the name of the person who created it, nil
// once that user is deleted.
type Key struct {
	store.ApiKey
	Owner *string
}

// List answers every key, newest first.
func List(ctx context.Context, db store.DBTX) ([]Key, error) {
	rows, err := store.New(db).ListAPIKeys(ctx)
	if err != nil {
		return nil, fmt.Errorf("apikeys: list: %w", err)
	}
	out := make([]Key, 0, len(rows))
	for _, r := range rows {
		out = append(out, Key{ApiKey: r.ApiKey, Owner: r.CreatedByName})
	}
	return out, nil
}

// owned reads the key id names for user, refusing it to a member who did
// not create it.
func owned(ctx context.Context, q *store.Queries, id string, user store.User) (Key, error) {
	var uid pgtype.UUID
	if err := uid.Scan(id); err != nil {
		return Key{}, ErrNotFound
	}
	row, err := q.GetAPIKey(ctx, uid)
	if errors.Is(err, pgx.ErrNoRows) {
		return Key{}, ErrNotFound
	}
	if err != nil {
		return Key{}, fmt.Errorf("apikeys: get: %w", err)
	}
	if !auth.Admin(user) && row.ApiKey.CreatedBy != user.ID {
		return Key{}, ErrNotOwner
	}
	return Key{ApiKey: row.ApiKey, Owner: row.CreatedByName}, nil
}

// SetLimit sets the hourly limit of the key id names for user, or removes
// it when limit is nil.
func SetLimit(ctx context.Context, db store.DBTX, id string, user store.User, limit *int32) (Key, error) {
	q := store.New(db)
	k, err := owned(ctx, q, id, user)
	if err != nil {
		return Key{}, err
	}
	row, err := q.SetAPIKeyLimit(ctx, store.SetAPIKeyLimitParams{ID: k.ID, MessagesPerHour: limit})
	if errors.Is(err, pgx.ErrNoRows) {
		return Key{}, ErrNotFound
	}
	if err != nil {
		return Key{}, fmt.Errorf("apikeys: set limit: %w", err)
	}
	return Key{ApiKey: row, Owner: k.Owner}, nil
}

// Revoke stops the key id names for user from authenticating; revoking
// twice keeps the first time.
func Revoke(ctx context.Context, db store.DBTX, id string, user store.User, now time.Time) error {
	q := store.New(db)
	k, err := owned(ctx, q, id, user)
	if err != nil {
		return err
	}
	_, err = q.RevokeAPIKey(ctx, store.RevokeAPIKeyParams{ID: k.ID, At: store.Time(now)})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("apikeys: revoke: %w", err)
	}
	return nil
}
