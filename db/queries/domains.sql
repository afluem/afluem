-- name: InsertDomain :one
INSERT INTO domains (name, dkim_selector, dkim_public_key, dkim_private_key)
VALUES ($1, $2, $3, $4)
ON CONFLICT (name) DO NOTHING
RETURNING *;

-- name: GetDomain :one
SELECT * FROM domains WHERE id = $1;

-- name: GetDomainByName :one
SELECT * FROM domains WHERE name = $1;

-- name: ListDomains :many
SELECT * FROM domains ORDER BY name;

-- name: ListDomainRecords :many
SELECT * FROM domain_records WHERE domain_id = ANY(sqlc.arg(ids)::uuid[]) ORDER BY domain_id, kind;

-- name: UpsertDomainRecord :exec
INSERT INTO domain_records (domain_id, kind, state, found) VALUES ($1, $2, $3, $4)
ON CONFLICT (domain_id, kind) DO UPDATE SET state = EXCLUDED.state, found = EXCLUDED.found;

-- name: SetDomainChecked :one
UPDATE domains SET checked_at = sqlc.arg(at), last_check = sqlc.arg(last_check) WHERE id = $1
RETURNING *;

-- name: ListDomainsDue :many
SELECT * FROM domains WHERE checked_at IS NULL OR checked_at < sqlc.arg(before)::timestamptz
ORDER BY checked_at NULLS FIRST
LIMIT sqlc.arg(max);
