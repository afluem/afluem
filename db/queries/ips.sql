-- name: ListIPPools :many
SELECT * FROM ip_pools ORDER BY name;

-- name: GetIPPool :one
SELECT * FROM ip_pools WHERE id = $1;

-- name: ListIPs :many
SELECT * FROM ips WHERE public_address IS NOT NULL ORDER BY created_at, public_address;

-- name: ListAllIPs :many
SELECT * FROM ips ORDER BY created_at, id;

-- name: ListIPsByAddress :many
SELECT id, public_address::text AS public_address FROM ips WHERE public_address = ANY(sqlc.arg(addresses)::text[]);

-- name: GetIPByAddress :one
SELECT * FROM ips WHERE public_address = $1;

-- name: InsertPendingIP :one
INSERT INTO ips (pool_id, network_interface_id, node_id)
VALUES ($1, $2, (SELECT n.id FROM mta_nodes n WHERE n.network_interface_id = $2 ORDER BY n.seen_at DESC LIMIT 1))
RETURNING *;

-- name: InsertAdoptedIP :one
INSERT INTO ips (pool_id, network_interface_id, allocation_id, public_address, managed_by, warmed, node_id)
VALUES ($1, $2, $3, $4, 'external', $5, (SELECT n.id FROM mta_nodes n WHERE n.network_interface_id = $2 ORDER BY n.seen_at DESC LIMIT 1))
RETURNING *;

-- name: SetIPAdoptedReverseDNS :exec
UPDATE ips SET hostname = $2, ptr_requested_at = sqlc.arg(at) WHERE id = $1;

-- name: GetIPByAllocation :one
SELECT * FROM ips WHERE allocation_id = $1;

-- name: SetIPPrivate :exec
UPDATE ips SET private_address = $2 WHERE id = $1;

-- name: SetIPAllocation :exec
UPDATE ips SET allocation_id = $2, public_address = $3 WHERE id = $1;

-- name: SetIPAssociation :one
UPDATE ips SET association_id = $2, allocated_at = sqlc.arg(allocated_at) WHERE id = $1
RETURNING *;

-- name: DeleteIP :exec
DELETE FROM ips WHERE id = $1;

-- name: ClaimProvisioningIP :one
SELECT * FROM ips
WHERE state = 'provisioning' AND allocated_at IS NOT NULL AND next_attempt_at <= sqlc.arg(now)::timestamptz
ORDER BY next_attempt_at, id
LIMIT 1
FOR UPDATE SKIP LOCKED;

-- name: SetIPHostname :exec
UPDATE ips SET hostname = $2 WHERE id = $1;

-- name: SetIPReverseDNSRequested :exec
UPDATE ips SET ptr_requested_at = sqlc.arg(at), last_error = NULL, next_attempt_at = sqlc.arg(next_attempt_at)
WHERE id = $1;

-- name: SetIPReverseDNS :exec
UPDATE ips SET reverse_dns_at = sqlc.arg(at), ptr = sqlc.arg(ptr), last_error = NULL, next_attempt_at = sqlc.arg(at)
WHERE id = $1;

-- name: PostponeIP :exec
UPDATE ips SET last_error = sqlc.arg(last_error), next_attempt_at = sqlc.arg(next_attempt_at)
WHERE id = $1;

-- name: ClearIPDrift :exec
DELETE FROM ip_drift WHERE NOT (kind || ' ' || address = ANY(sqlc.arg(keep)::text[]));

-- name: UpsertIPDrift :exec
INSERT INTO ip_drift (kind, address, detail, since) VALUES ($1, $2, $3, sqlc.arg(since))
ON CONFLICT (kind, address) DO UPDATE SET detail = EXCLUDED.detail;

-- name: ListIPDrift :many
SELECT * FROM ip_drift ORDER BY since, kind, address;

-- name: UpsertIPBlocklist :exec
INSERT INTO ip_blocklists (ip_id, zone, listed, answer, checked_at) VALUES ($1, $2, $3, $4, sqlc.arg(checked_at))
ON CONFLICT (ip_id, zone) DO UPDATE SET listed = EXCLUDED.listed, answer = EXCLUDED.answer, checked_at = EXCLUDED.checked_at;

-- name: ListIPBlocklists :many
SELECT * FROM ip_blocklists WHERE ip_id = $1 ORDER BY zone;

-- name: SetIPBlocklistsClear :exec
UPDATE ips SET blocklists_at = sqlc.arg(at), last_error = NULL, next_attempt_at = sqlc.arg(at)
WHERE id = $1;

-- name: InsertIPPool :one
INSERT INTO ip_pools (name) VALUES ($1)
ON CONFLICT (name) DO NOTHING
RETURNING *;

-- name: DeleteEmptyIPPool :execrows
DELETE FROM ip_pools p
WHERE p.id = $1 AND p.name <> 'default' AND NOT EXISTS (SELECT 1 FROM ips WHERE ips.pool_id = p.id)
    AND NOT EXISTS (SELECT 1 FROM mta_queue m WHERE m.pool_id = p.id);

-- name: MoveIP :one
UPDATE ips SET pool_id = sqlc.arg(pool_id) WHERE public_address = sqlc.arg(address)
RETURNING *;

-- name: PauseIP :one
UPDATE ips SET paused_at = COALESCE(paused_at, sqlc.arg(at)), paused_reason = sqlc.narg(reason)
WHERE public_address = sqlc.arg(address)
RETURNING *;

-- name: ResumeIP :one
UPDATE ips SET paused_at = NULL, paused_reason = NULL WHERE public_address = sqlc.arg(address)
RETURNING *;

-- name: GetIPPoolByName :one
SELECT * FROM ip_pools WHERE name = $1;

-- name: StartIPWarmup :exec
UPDATE ips SET state = CASE WHEN warmed THEN 'active' ELSE 'warming' END, warmup_started_at = sqlc.arg(at), last_error = NULL
WHERE id = $1;

-- name: FinishIPWarmups :execrows
UPDATE ips SET state = 'active'
WHERE state = 'warming' AND warmup_started_at < sqlc.arg(before)::timestamptz;

-- name: ListIPSentSince :many
SELECT ip_id, sum(sent)::bigint AS sent FROM ip_sends WHERE hour >= sqlc.arg(since)::timestamptz GROUP BY ip_id;

-- name: SetIPSPF :exec
UPDATE ips SET spf_at = sqlc.arg(at), last_error = NULL, next_attempt_at = sqlc.arg(at)
WHERE id = $1;

-- name: ListIPAddresses :many
SELECT public_address::text FROM ips WHERE public_address IS NOT NULL ORDER BY public_address;

-- name: AddIPOutcome :exec
INSERT INTO ip_rollups (ip_id, hour, mailbox, shard, delivered, deferred, returned)
VALUES ($1, sqlc.arg(hour), $2, pg_backend_pid() % 16, sqlc.arg(delivered), sqlc.arg(deferred), sqlc.arg(returned))
ON CONFLICT (ip_id, hour, mailbox, shard) DO UPDATE SET
    delivered = ip_rollups.delivered + excluded.delivered,
    deferred = ip_rollups.deferred + excluded.deferred,
    returned = ip_rollups.returned + excluded.returned;

-- name: ListIPOutcomesSince :many
SELECT ip_id, sum(deferred)::bigint AS deferred, sum(delivered + deferred + returned)::bigint AS attempts
FROM ip_rollups WHERE hour >= sqlc.arg(since)::timestamptz
GROUP BY ip_id;

-- name: ListIPMailboxes :many
SELECT mailbox, sum(delivered)::bigint AS delivered, sum(deferred)::bigint AS deferred, sum(returned)::bigint AS returned
FROM ip_rollups WHERE ip_id = $1 AND hour >= sqlc.arg(since)::timestamptz
GROUP BY mailbox
ORDER BY sum(delivered + deferred + returned) DESC, mailbox;

-- name: ListIPDailySent :many
SELECT (hour AT TIME ZONE 'UTC')::date AS day, sum(sent)::bigint AS sent
FROM ip_sends WHERE ip_id = $1 AND hour >= sqlc.arg(since)::timestamptz
GROUP BY 1 ORDER BY 1;
