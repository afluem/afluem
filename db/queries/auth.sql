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

-- name: InsertMember :one
INSERT INTO users (email, name, role, password_hash, created_at)
VALUES (sqlc.arg(email), sqlc.arg(name), 'member', sqlc.arg(password_hash), sqlc.arg(at))
RETURNING *;

-- name: ListSignupDomains :many
SELECT name FROM signup_domains ORDER BY name;

-- name: SignupDomainAllowed :one
SELECT EXISTS (SELECT 1 FROM signup_domains WHERE name = $1);

-- name: ReplaceSignupDomains :exec
WITH gone AS (
    DELETE FROM signup_domains WHERE NOT (name = ANY(sqlc.arg(names)::text[]))
)
INSERT INTO signup_domains (name, created_at)
SELECT unnest(sqlc.arg(names)::text[]), sqlc.arg(at)
ON CONFLICT (name) DO NOTHING;

-- name: GetSignupSender :one
SELECT COALESCE((SELECT sender FROM signup_settings), '')::text;

-- name: SetSignupSender :exec
INSERT INTO signup_settings (singleton, sender, updated_at) VALUES (true, sqlc.arg(sender), sqlc.arg(at))
ON CONFLICT (singleton) DO UPDATE SET sender = EXCLUDED.sender, updated_at = EXCLUDED.updated_at;

-- name: GetSignupCode :one
SELECT * FROM signup_codes WHERE email = $1 FOR UPDATE;

-- name: UpsertSignupCode :one
INSERT INTO signup_codes (email, name, password_hash, code_hash, attempts, sent_at, expires_at)
VALUES (sqlc.arg(email), sqlc.arg(name), sqlc.arg(password_hash), sqlc.arg(code_hash), 0, sqlc.arg(at), sqlc.arg(expires_at))
ON CONFLICT (email) DO UPDATE SET
    name = EXCLUDED.name, password_hash = EXCLUDED.password_hash, code_hash = EXCLUDED.code_hash,
    attempts = 0, sent_at = EXCLUDED.sent_at, expires_at = EXCLUDED.expires_at
WHERE signup_codes.sent_at <= sqlc.arg(resend_after)
RETURNING *;

-- name: RecordSignupCodeAttempt :exec
UPDATE signup_codes SET attempts = attempts + 1 WHERE email = $1;

-- name: DeleteSignupCode :exec
DELETE FROM signup_codes WHERE email = $1;

-- name: DeleteExpiredSignupCodes :exec
DELETE FROM signup_codes WHERE email IN (
    SELECT x.email FROM signup_codes x WHERE x.expires_at <= sqlc.arg(at) LIMIT 100
);

-- name: GetIdentityUser :one
SELECT u.* FROM identities i JOIN users u ON u.id = i.user_id
WHERE i.provider = $1 AND i.subject = $2;

-- name: InsertIdentity :exec
INSERT INTO identities (provider, subject, user_id, email, created_at)
VALUES ($1, $2, $3, $4, sqlc.arg(at))
ON CONFLICT (provider, subject) DO NOTHING;
