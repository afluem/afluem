-- name: InsertMTAQueue :one
INSERT INTO mta_queue (id, recipient, recipient_domain, mail_from, sending_domain, pool_id, raw)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING id, recipient, recipient_domain, mail_from, sending_domain, pool_id, state, attempts, next_attempt_at, created_at;

-- name: GetMTAQueue :one
SELECT * FROM mta_queue WHERE id = $1;

-- name: DomainForSending :one
SELECT * FROM domains WHERE name = ANY(sqlc.arg(names)::text[])
ORDER BY length(name) DESC
LIMIT 1;

-- name: GetDefaultIPPool :one
SELECT * FROM ip_pools WHERE name = 'default';
