package httpapi

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/apikeys"
	"github.com/afluem/afluem/internal/store"
)

func apiKeyOf(k store.ApiKey) ApiKey {
	out := ApiKey{Id: k.ID.String(), Name: k.Name, Prefix: k.Prefix, CreatedAt: k.CreatedAt.Time.UTC()}
	if k.LastUsedAt.Valid {
		out.LastUsedAt = new(k.LastUsedAt.Time.UTC())
	}
	if k.RevokedAt.Valid {
		out.RevokedAt = new(k.RevokedAt.Time.UTC())
	}
	return out
}

// ListApiKeys answers every key, newest first.
func (s Server) ListApiKeys(ctx context.Context, _ ListApiKeysRequestObject) (ListApiKeysResponseObject, error) {
	keys, err := store.New(s.pool).ListAPIKeys(ctx)
	if err != nil {
		return nil, fmt.Errorf("api keys: %w", err)
	}
	out := ListApiKeys200JSONResponse{Data: []ApiKey{}}
	for _, k := range keys {
		out.Data = append(out.Data, apiKeyOf(k))
	}
	return out, nil
}

// CreateApiKey creates a key and answers its secret once.
func (s Server) CreateApiKey(ctx context.Context, req CreateApiKeyRequestObject) (CreateApiKeyResponseObject, error) {
	if req.Body == nil {
		return nil, badRequest("name is required")
	}
	k, key, err := apikeys.Create(ctx, store.New(s.pool), req.Body.Name, time.Now())
	if errors.Is(err, apikeys.ErrName) {
		return nil, badRequest("name must be 1 to 64 characters")
	}
	if err != nil {
		return nil, fmt.Errorf("create api key: %w", err)
	}
	a := apiKeyOf(k)
	return CreateApiKey201JSONResponse{Id: a.Id, Name: a.Name, Prefix: a.Prefix, CreatedAt: a.CreatedAt, Key: key}, nil
}

// RevokeApiKey stops a key from authenticating; revoking twice keeps the
// first time.
func (s Server) RevokeApiKey(ctx context.Context, req RevokeApiKeyRequestObject) (RevokeApiKeyResponseObject, error) {
	var id pgtype.UUID
	if err := id.Scan(req.Id); err != nil {
		return nil, notFound("no API key " + req.Id)
	}
	_, err := store.New(s.pool).RevokeAPIKey(ctx, store.RevokeAPIKeyParams{ID: id, At: ts(time.Now())})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound("no API key " + req.Id)
	}
	if err != nil {
		return nil, fmt.Errorf("revoke api key: %w", err)
	}
	return RevokeApiKey204Response{}, nil
}
