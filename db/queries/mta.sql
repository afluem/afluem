-- name: InsertMTAQueue :one
INSERT INTO mta_queue (id, recipient, recipient_domain, mailbox, mail_from, sending_domain, pool_id, raw, next_attempt_at, created_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, sqlc.arg(at), sqlc.arg(at))
RETURNING id, recipient, recipient_domain, mail_from, sending_domain, pool_id, state, attempts, next_attempt_at, created_at;

-- name: GetMTAQueue :one
SELECT * FROM mta_queue WHERE id = $1;

-- name: DomainForSending :one
SELECT * FROM domains WHERE name = ANY(sqlc.arg(names)::text[])
ORDER BY length(name) DESC
LIMIT 1;

-- name: GetDefaultIPPool :one
SELECT * FROM ip_pools WHERE name = 'default';

-- name: ReapMTAQueue :execrows
UPDATE mta_queue SET state = 'queued'
WHERE state = 'sending' AND next_attempt_at < sqlc.arg(now)::timestamptz;

-- name: ClaimMTAQueue :many
UPDATE mta_queue SET state = 'sending', attempts = attempts + 1, next_attempt_at = sqlc.arg(lease_until)::timestamptz
WHERE id IN (
    SELECT id FROM mta_queue
    WHERE state = 'queued' AND next_attempt_at <= sqlc.arg(now)::timestamptz
        AND NOT EXISTS (SELECT 1 FROM mta_pauses p WHERE p.mailbox = mta_queue.mailbox)
    ORDER BY next_attempt_at
    LIMIT sqlc.arg(max)
    FOR UPDATE SKIP LOCKED
)
RETURNING *;

-- name: RescheduleMTAQueue :exec
UPDATE mta_queue SET state = 'queued', next_attempt_at = sqlc.arg(next_attempt_at), last_error = sqlc.arg(last_error)
WHERE id = $1;

-- name: DeleteMTAQueue :exec
DELETE FROM mta_queue WHERE id = $1;

-- name: ListSendingIPs :many
SELECT * FROM ips
WHERE pool_id = $1 AND state IN ('warming', 'active') AND reverse_dns_at IS NOT NULL AND paused_at IS NULL AND private_address IS NOT NULL
ORDER BY public_address;

-- name: PauseMailbox :one
INSERT INTO mta_pauses (mailbox, paused_at) VALUES ($1, sqlc.arg(at))
ON CONFLICT (mailbox) DO UPDATE SET paused_at = mta_pauses.paused_at
RETURNING *;

-- name: ResumeMailbox :exec
DELETE FROM mta_pauses WHERE mailbox = $1;

-- name: GetMailboxPause :one
SELECT * FROM mta_pauses WHERE mailbox = $1;

-- name: ListMailboxPauses :many
SELECT * FROM mta_pauses ORDER BY mailbox;

-- name: RetryMailbox :execrows
UPDATE mta_queue SET next_attempt_at = sqlc.arg(now)
WHERE state = 'queued' AND mailbox = sqlc.arg(mailbox) AND attempts > 0 AND next_attempt_at > sqlc.arg(now);

-- name: InsertMTASession :exec
INSERT INTO mta_sessions (message_id, started_at, mx, ip, tls, reply_code, reply_enhanced, reply_category, reply_text, duration_ms, next_attempt_at, transcript)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12);

-- name: ListMTASessions :many
SELECT * FROM mta_sessions WHERE message_id = $1 ORDER BY started_at, id;

-- name: ClaimMTAQueueRow :one
UPDATE mta_queue SET state = 'sending', attempts = attempts + 1, next_attempt_at = sqlc.arg(lease_until)::timestamptz
WHERE id = $1 AND state = 'queued'
RETURNING *;

-- name: GetLocalMessage :one
SELECT m.* FROM messages m
JOIN provider_connections c ON c.id = m.connection_id
WHERE c.provider = 'afluem' AND m.provider_message_id = $1;

-- name: LockIP :one
SELECT id FROM ips WHERE id = $1 FOR UPDATE;

-- name: IPSentSince :one
SELECT coalesce(sum(sent), 0)::bigint FROM ip_sends WHERE ip_id = $1 AND hour >= sqlc.arg(since)::timestamptz;

-- name: AddIPSend :exec
INSERT INTO ip_sends (ip_id, hour, sent) VALUES ($1, sqlc.arg(hour), 1)
ON CONFLICT (ip_id, hour) DO UPDATE SET sent = ip_sends.sent + 1;

-- name: SetMessageOrigin :exec
UPDATE messages SET source_type = sqlc.narg(source_type), source_id = sqlc.narg(source_id), ip_pool_id = sqlc.arg(ip_pool_id)
WHERE connection_id = $1 AND provider_message_id = $2;

-- name: TouchPoolSource :exec
INSERT INTO pool_sources (pool_id, source_type, source_id, last_sent_at) VALUES ($1, $2, $3, sqlc.arg(at))
ON CONFLICT (pool_id, source_type, source_id) DO UPDATE SET last_sent_at = EXCLUDED.last_sent_at
WHERE pool_sources.last_sent_at < EXCLUDED.last_sent_at - interval '1 minute';

-- name: ListPoolSources :many
SELECT s.pool_id, s.source_type, s.source_id, coalesce(k.name, '') AS name
FROM pool_sources s
LEFT JOIN api_keys k ON s.source_type = 'api_key' AND k.id::text = s.source_id
WHERE s.last_sent_at >= sqlc.arg(since)
ORDER BY s.pool_id, s.source_type, name, s.source_id;
