package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/afluem/afluem/internal/apikeys"
	"github.com/afluem/afluem/internal/store"
)

// apiKeyOf answers k, created by the user named owner (nil when that
// user was deleted).
func apiKeyOf(k store.ApiKey, owner *string) ApiKey {
	out := ApiKey{Id: k.ID.String(), Name: k.Name, Prefix: k.Prefix, Permission: ApiKeyPermission(k.Permission), CreatedAt: k.CreatedAt.Time.UTC()}
	if k.CreatedBy.Valid && owner != nil {
		out.CreatedBy = &UserRef{Id: k.CreatedBy.String(), Name: *owner}
	}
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
	keys, err := apikeys.List(ctx, s.pool)
	if err != nil {
		return nil, err
	}
	out := ListApiKeys200JSONResponse{Data: []ApiKey{}}
	for _, k := range keys {
		out.Data = append(out.Data, apiKeyOf(k.ApiKey, k.Owner))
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
	user := sessionUser(ctx)
	k, key, err := apikeys.Create(ctx, s.pool, apikeys.New{Name: req.Body.Name, Owner: user.ID, MessagesPerHour: limit, Permission: string(store.Deref(req.Body.Permission))}, time.Now())
	if errors.Is(err, apikeys.ErrName) {
		return nil, badRequest("name must be 1 to 64 characters")
	}
	if err != nil {
		return nil, fmt.Errorf("create api key: %w", err)
	}
	a := apiKeyOf(k, &user.Name)
	return CreateApiKey201JSONResponse{Id: a.Id, Name: a.Name, Prefix: a.Prefix, Permission: a.Permission, CreatedAt: a.CreatedAt, MessagesPerHour: a.MessagesPerHour, CreatedBy: a.CreatedBy, Key: key}, nil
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

// keyError answers an error of apikeys about the key id.
func keyError(id string, err error) error {
	switch {
	case errors.Is(err, apikeys.ErrNotFound):
		return notFound("no API key " + id)
	case errors.Is(err, apikeys.ErrNotOwner):
		return problem{http.StatusForbidden, codeAdminRequired, "only the person who created the key or an admin may change it"}
	}
	return err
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
	k, err := apikeys.SetLimit(ctx, s.pool, req.Id, sessionUser(ctx), limit)
	if err != nil {
		return nil, keyError(req.Id, err)
	}
	return UpdateApiKey200JSONResponse(apiKeyOf(k.ApiKey, k.Owner)), nil
}

// RevokeApiKey stops a key from authenticating; revoking twice keeps the
// first time.
func (s Server) RevokeApiKey(ctx context.Context, req RevokeApiKeyRequestObject) (RevokeApiKeyResponseObject, error) {
	if err := apikeys.Revoke(ctx, s.pool, req.Id, sessionUser(ctx), time.Now()); err != nil {
		return nil, keyError(req.Id, err)
	}
	return RevokeApiKey204Response{}, nil
}
