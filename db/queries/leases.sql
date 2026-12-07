-- name: TakeLease :one
INSERT INTO leases AS l (name, holder, expires_at)
VALUES (sqlc.arg(name), sqlc.arg(holder), now() + make_interval(secs => sqlc.arg(ttl_seconds)::float8))
ON CONFLICT (name) DO UPDATE SET holder = EXCLUDED.holder, expires_at = EXCLUDED.expires_at
WHERE l.holder = EXCLUDED.holder OR l.expires_at < now()
RETURNING expires_at;

-- name: ReleaseLease :exec
DELETE FROM leases WHERE name = sqlc.arg(name) AND holder = sqlc.arg(holder);
