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
	out := ApiKey{Id: k.ID.String(), Name: k.Name, Prefix: k.Prefix, Permission: ApiKeyPermission(k.Permission), CreatedAt: k.CreatedAt.Time.UTC()}
	if k.LastUsedAt.Valid {
		out.LastUsedAt = new(k.LastUsedAt.Time.UTC())
	}
	if k.RevokedAt.Valid {
		out.RevokedAt = new(k.RevokedAt.Time.UTC())
	}
	if k.MessagesPerHour != nil {
		out.MessagesPerHour = new(int(*k.MessagesPerHour))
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
	limit, err := hourlyLimit(req.Body.MessagesPerHour, 1)
	if err != nil {
		return nil, err
	}
	if err := checkEnum(req.Body.Permission, "permission must be sending_access or full_access"); err != nil {
		return nil, err
	}
	permission := apikeys.SendingAccess
	if req.Body.Permission != nil {
		permission = apikeys.Permission(*req.Body.Permission)
	}
	var k store.ApiKey
	var key string
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		if k, key, err = apikeys.Create(ctx, q, req.Body.Name, permission, time.Now()); err != nil || limit == nil {
			return err
		}
		k, err = q.SetAPIKeyLimit(ctx, store.SetAPIKeyLimitParams{ID: k.ID, MessagesPerHour: limit})
		return err
	})
	if errors.Is(err, apikeys.ErrName) {
		return nil, badRequest("name must be 1 to 64 characters")
	}
	if errors.Is(err, apikeys.ErrPermission) {
		return nil, badRequest("permission must be sending_access or full_access")
	}
	if err != nil {
		return nil, fmt.Errorf("create api key: %w", err)
	}
	a := apiKeyOf(k)
	return CreateApiKey201JSONResponse{Id: a.Id, Name: a.Name, Prefix: a.Prefix, CreatedAt: a.CreatedAt, MessagesPerHour: a.MessagesPerHour, Permission: a.Permission, Key: key}, nil
}

const maxHourlyLimit = 100_000_000

// hourlyLimit checks a messages_per_hour value; below lowest is refused,
// and 0, when lowest allows it, means no limit.
func hourlyLimit(n *int, lowest int) (*int32, error) {
	if n == nil {
		return nil, nil
	}
	if *n < lowest || *n > maxHourlyLimit {
		return nil, badRequest(fmt.Sprintf("messages_per_hour must be %d to %d", lowest, maxHourlyLimit))
	}
	if *n == 0 {
		return nil, nil
	}
	return new(int32(*n)), nil //nolint:gosec // G115: at most maxHourlyLimit
}

// UpdateApiKey sets or removes a key's hourly limit.
func (s Server) UpdateApiKey(ctx context.Context, req UpdateApiKeyRequestObject) (UpdateApiKeyResponseObject, error) {
	if req.Body == nil {
		return nil, badRequest("messages_per_hour is required")
	}
	limit, err := hourlyLimit(&req.Body.MessagesPerHour, 0)
	if err != nil {
		return nil, err
	}
	var id pgtype.UUID
	if err := id.Scan(req.Id); err != nil {
		return nil, notFound("no API key " + req.Id)
	}
	k, err := store.New(s.pool).SetAPIKeyLimit(ctx, store.SetAPIKeyLimitParams{ID: id, MessagesPerHour: limit})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound("no API key " + req.Id)
	}
	if err != nil {
		return nil, fmt.Errorf("update api key: %w", err)
	}
	return UpdateApiKey200JSONResponse(apiKeyOf(k)), nil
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
