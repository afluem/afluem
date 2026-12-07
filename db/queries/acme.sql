-- name: GetACMECache :one
SELECT sealed FROM acme_cache WHERE key = $1;

-- name: PutACMECache :exec
INSERT INTO acme_cache (key, sealed, updated_at) VALUES ($1, $2, now())
ON CONFLICT (key) DO UPDATE SET sealed = EXCLUDED.sealed, updated_at = now();

-- name: DeleteACMECache :exec
DELETE FROM acme_cache WHERE key = $1;

-- name: SeeListener :exec
INSERT INTO listeners (name, address, port, tls, auth, max_message_bytes, seen_at)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (name) DO UPDATE SET address = EXCLUDED.address, port = EXCLUDED.port, tls = EXCLUDED.tls,
    auth = EXCLUDED.auth, max_message_bytes = EXCLUDED.max_message_bytes, seen_at = EXCLUDED.seen_at;

-- name: ListListeners :many
SELECT * FROM listeners ORDER BY port, name;

-- name: ListACMECertificates :many
SELECT key, updated_at FROM acme_cache WHERE strpos(key, '+') = 0 ORDER BY key;
