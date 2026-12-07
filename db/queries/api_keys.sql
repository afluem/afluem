-- name: InsertAPIKey :one
INSERT INTO api_keys (name, prefix, secret_hash, created_at, created_by, messages_per_hour, permission)
VALUES ($1, $2, $3, sqlc.arg(at), sqlc.narg(created_by), sqlc.narg(messages_per_hour), sqlc.arg(permission))
RETURNING *;

-- name: ListAPIKeys :many
SELECT sqlc.embed(k), u.name AS created_by_name
FROM api_keys k LEFT JOIN users u ON u.id = k.created_by
ORDER BY k.created_at DESC, k.id;

-- name: GetAPIKey :one
SELECT sqlc.embed(k), u.name AS created_by_name
FROM api_keys k LEFT JOIN users u ON u.id = k.created_by
WHERE k.id = $1;

-- name: RevokeAPIKey :one
UPDATE api_keys SET revoked_at = coalesce(revoked_at, sqlc.arg(at)) WHERE id = $1
RETURNING *;

-- name: GetActiveAPIKeyByPrefix :one
SELECT * FROM api_keys WHERE prefix = $1 AND revoked_at IS NULL;

-- name: TouchAPIKey :exec
UPDATE api_keys SET last_used_at = date_trunc('minute', sqlc.arg(at)::timestamptz)
WHERE id = $1 AND (last_used_at IS NULL OR last_used_at < date_trunc('minute', sqlc.arg(at)::timestamptz));

-- name: GetIdempotencyKey :one
SELECT * FROM idempotency_keys WHERE api_key_id = $1 AND key = $2 AND created_at > sqlc.arg(since);

-- name: DeleteExpiredIdempotencyKey :exec
DELETE FROM idempotency_keys WHERE api_key_id = $1 AND key = $2 AND created_at <= sqlc.arg(before);

-- name: InsertIdempotencyKey :exec
INSERT INTO idempotency_keys (api_key_id, key, request_hash, response, created_at) VALUES ($1, $2, $3, $4, sqlc.arg(at));

-- name: SetAPIKeyLimit :one
UPDATE api_keys SET messages_per_hour = sqlc.narg(messages_per_hour) WHERE id = $1
RETURNING *;
