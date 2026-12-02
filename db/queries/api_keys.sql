-- name: InsertAPIKey :one
INSERT INTO api_keys (name, prefix, secret_hash, created_at) VALUES ($1, $2, $3, sqlc.arg(at))
RETURNING *;

-- name: ListAPIKeys :many
SELECT * FROM api_keys ORDER BY created_at DESC, id;

-- name: RevokeAPIKey :one
UPDATE api_keys SET revoked_at = coalesce(revoked_at, sqlc.arg(at)) WHERE id = $1
RETURNING *;
