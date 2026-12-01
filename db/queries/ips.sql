-- name: ListIPPools :many
SELECT * FROM ip_pools ORDER BY name;

-- name: GetIPPool :one
SELECT * FROM ip_pools WHERE id = $1;

-- name: ListIPs :many
SELECT * FROM ips ORDER BY created_at, public_address;

-- name: GetIPByAddress :one
SELECT * FROM ips WHERE public_address = $1;

-- name: InsertIP :one
INSERT INTO ips (pool_id, public_address, private_address, network_interface_id, allocation_id, association_id, allocated_at)
VALUES ($1, $2, $3, $4, $5, $6, sqlc.arg(allocated_at))
RETURNING *;

-- name: ClaimProvisioningIP :one
SELECT * FROM ips
WHERE state = 'provisioning' AND next_attempt_at <= sqlc.arg(now)::timestamptz
ORDER BY next_attempt_at, id
LIMIT 1
FOR UPDATE SKIP LOCKED;

-- name: SetIPReverseDNS :exec
UPDATE ips SET reverse_dns_at = sqlc.arg(at), ptr = sqlc.arg(ptr), ptr_checked_at = sqlc.arg(at), last_error = NULL, next_attempt_at = sqlc.arg(at)
WHERE id = $1;

-- name: PostponeIP :exec
UPDATE ips SET last_error = sqlc.arg(last_error), next_attempt_at = sqlc.arg(next_attempt_at)
WHERE id = $1;
