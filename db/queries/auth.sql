-- name: CountUsers :one
SELECT count(*) FROM users;

-- name: InsertFirstAdmin :one
INSERT INTO users (email, name, role, password_hash, created_at)
SELECT sqlc.arg(email), sqlc.arg(name), 'admin', sqlc.arg(password_hash), sqlc.arg(at)
WHERE NOT EXISTS (SELECT 1 FROM users)
RETURNING *;

-- name: GetUserByEmail :one
SELECT * FROM users WHERE lower(email) = lower(sqlc.arg(email));

-- name: GetUser :one
SELECT * FROM users WHERE id = $1;

-- name: RecordFailedLogin :exec
UPDATE users SET
    failed_logins = CASE WHEN failed_since IS NULL OR failed_since <= sqlc.arg(window_start) THEN 1 ELSE failed_logins + 1 END,
    failed_since = CASE WHEN failed_since IS NULL OR failed_since <= sqlc.arg(window_start) THEN sqlc.arg(at) ELSE failed_since END
WHERE id = $1;

-- name: ClearFailedLogins :exec
UPDATE users SET failed_logins = 0, failed_since = NULL WHERE id = $1;

-- name: InsertSession :exec
INSERT INTO sessions (token_hash, user_id, created_at, last_seen_at, expires_at) VALUES ($1, $2, sqlc.arg(at), sqlc.arg(at), sqlc.arg(expires_at));

-- name: GetSessionUser :one
SELECT s.token_hash, s.last_seen_at, s.expires_at, s.created_at AS session_created_at, sqlc.embed(u)
FROM sessions s JOIN users u ON u.id = s.user_id
WHERE s.token_hash = $1;

-- name: TouchSession :exec
UPDATE sessions SET last_seen_at = sqlc.arg(at)::timestamptz WHERE token_hash = $1 AND last_seen_at < sqlc.arg(at)::timestamptz - interval '1 minute';

-- name: DeleteSession :exec
DELETE FROM sessions WHERE token_hash = $1;

-- name: DeleteExpiredSessions :exec
DELETE FROM sessions WHERE token_hash IN (
    SELECT x.token_hash FROM sessions x WHERE x.expires_at <= sqlc.arg(at) OR x.last_seen_at <= sqlc.arg(idle_before) LIMIT 100
);
