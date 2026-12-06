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
SELECT g.id AS grant_id, g.scope, t.expires_at, c.id AS client_id, c.name AS client_name, sqlc.embed(u)
FROM oauth_tokens t
JOIN oauth_grants g ON g.id = t.grant_id
JOIN oauth_clients c ON c.id = g.client_id
JOIN users u ON u.id = g.user_id
WHERE t.token_hash = $1 AND t.kind = 'access' AND g.revoked_at IS NULL;

-- name: TouchOAuthGrant :exec
UPDATE oauth_grants SET last_used_at = sqlc.arg(at)::timestamptz
WHERE id = $1 AND (last_used_at IS NULL OR last_used_at < date_trunc('minute', sqlc.arg(at)::timestamptz));

-- name: GetOAuthRefreshForUpdate :one
SELECT t.used_at, t.expires_at, g.id AS grant_id, g.client_id, g.scope, g.revoked_at
FROM oauth_tokens t
JOIN oauth_grants g ON g.id = t.grant_id
WHERE t.token_hash = $1 AND t.kind = 'refresh'
FOR UPDATE OF t;

-- name: MarkOAuthTokenUsed :exec
UPDATE oauth_tokens SET used_at = sqlc.arg(at)::timestamptz WHERE token_hash = $1;

-- name: GetOAuthTokenGrant :one
SELECT g.id AS grant_id, g.client_id
FROM oauth_tokens t
JOIN oauth_grants g ON g.id = t.grant_id
WHERE t.token_hash = $1;

-- name: RevokeOAuthGrant :exec
UPDATE oauth_grants SET revoked_at = sqlc.arg(at)::timestamptz WHERE id = $1 AND revoked_at IS NULL;

-- name: RevokeOAuthGrantsOf :exec
UPDATE oauth_grants SET revoked_at = sqlc.arg(at)::timestamptz
WHERE client_id = $1 AND user_id = $2 AND revoked_at IS NULL;

-- name: DeleteRevokedOAuthTokens :exec
DELETE FROM oauth_tokens t USING oauth_grants g
WHERE g.id = t.grant_id AND (g.revoked_at IS NOT NULL OR t.expires_at <= sqlc.arg(now)::timestamptz);

-- name: GetOAuthGrant :one
SELECT * FROM oauth_grants WHERE id = $1;

-- name: CountOAuthGrants :one
SELECT count(*) FROM oauth_grants g
WHERE g.revoked_at IS NULL
  AND EXISTS (SELECT 1 FROM oauth_tokens t WHERE t.grant_id = g.id AND t.expires_at > sqlc.arg(now)::timestamptz);

-- name: ListOAuthGrants :many
SELECT g.id, c.name, u.email, g.created_at, g.last_used_at
FROM oauth_grants g
JOIN oauth_clients c ON c.id = g.client_id
JOIN users u ON u.id = g.user_id
WHERE g.revoked_at IS NULL
  AND EXISTS (SELECT 1 FROM oauth_tokens t WHERE t.grant_id = g.id AND t.expires_at > sqlc.arg(now)::timestamptz)
ORDER BY g.created_at DESC, g.id
LIMIT sqlc.arg(row_limit) OFFSET sqlc.arg(row_offset);

-- name: InsertOAuthClient :exec
INSERT INTO oauth_clients (id, name, redirect_uris, created_at) VALUES ($1, $2, $3, $4);

-- name: DeleteStaleOAuthClients :exec
DELETE FROM oauth_clients c
WHERE c.created_at < sqlc.arg(before)::timestamptz
  AND NOT EXISTS (SELECT 1 FROM oauth_grants g WHERE g.client_id = c.id)
  AND NOT EXISTS (SELECT 1 FROM oauth_codes o WHERE o.client_id = c.id);

-- name: CountUnusedOAuthClients :one
SELECT count(*) FROM oauth_clients c
WHERE NOT EXISTS (SELECT 1 FROM oauth_grants g WHERE g.client_id = c.id);
