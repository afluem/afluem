-- name: StaleDomainKeys :many
SELECT id, name, dkim_private_key FROM domains
WHERE get_byte(dkim_private_key, 0) <> 2 OR get_byte(dkim_private_key, 1) <> sqlc.arg(key_id)::integer
LIMIT sqlc.arg(max);

-- name: ResealDomainKey :execrows
UPDATE domains SET dkim_private_key = sqlc.arg(sealed)
WHERE id = sqlc.arg(id) AND dkim_private_key = sqlc.arg(old);

-- name: StaleWebhookSecrets :many
SELECT id, secret FROM webhooks
WHERE get_byte(secret, 0) <> 2 OR get_byte(secret, 1) <> sqlc.arg(key_id)::integer
LIMIT sqlc.arg(max);

-- name: ResealWebhookSecret :execrows
UPDATE webhooks SET secret = sqlc.arg(sealed)
WHERE id = sqlc.arg(id) AND secret = sqlc.arg(old);

-- name: StaleACMEEntries :many
SELECT key, sealed FROM acme_cache
WHERE get_byte(sealed, 0) <> 2 OR get_byte(sealed, 1) <> sqlc.arg(key_id)::integer
LIMIT sqlc.arg(max);

-- name: ResealACMEEntry :execrows
UPDATE acme_cache SET sealed = sqlc.arg(sealed)
WHERE key = sqlc.arg(key) AND sealed = sqlc.arg(old);
