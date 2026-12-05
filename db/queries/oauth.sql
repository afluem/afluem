-- name: GetOAuthClient :one
SELECT * FROM oauth_clients WHERE id = $1;

-- name: InsertOAuthCode :exec
INSERT INTO oauth_codes (code_hash, client_id, user_id, redirect_uri, code_challenge, scope, expires_at)
VALUES ($1, $2, $3, $4, $5, $6, $7);

-- name: TakeOAuthCode :one
DELETE FROM oauth_codes WHERE code_hash = $1 RETURNING *;

-- name: DeleteExpiredOAuthCodes :exec
DELETE FROM oauth_codes WHERE expires_at <= sqlc.arg(now)::timestamptz;

-- name: InsertOAuthGrant :one
INSERT INTO oauth_grants (client_id, user_id, scope, created_at)
VALUES ($1, $2, $3, $4)
RETURNING *;

-- name: InsertOAuthToken :exec
INSERT INTO oauth_tokens (token_hash, grant_id, kind, expires_at) VALUES ($1, $2, $3, $4);

-- name: GetOAuthAccess :one
SELECT g.id AS grant_id, g.scope, t.expires_at, sqlc.embed(u)
FROM oauth_tokens t
JOIN oauth_grants g ON g.id = t.grant_id
JOIN users u ON u.id = g.user_id
WHERE t.token_hash = $1 AND t.kind = 'access' AND g.revoked_at IS NULL;

-- name: TouchOAuthGrant :exec
UPDATE oauth_grants SET last_used_at = sqlc.arg(at)::timestamptz
WHERE id = $1 AND (last_used_at IS NULL OR last_used_at < date_trunc('minute', sqlc.arg(at)::timestamptz));
