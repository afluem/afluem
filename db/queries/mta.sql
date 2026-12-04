-- name: InsertMTAQueue :one
INSERT INTO mta_queue (id, recipient, recipient_domain, mailbox, mail_from, sending_domain, pool_id, raw, next_attempt_at, created_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, sqlc.arg(at), sqlc.arg(at))
RETURNING id, recipient, recipient_domain, mail_from, sending_domain, pool_id, state, attempts, next_attempt_at, created_at;

-- name: GetMTAQueue :one
SELECT * FROM mta_queue WHERE id = $1;

-- name: LockMTAQueueClaim :one
SELECT claim FROM mta_queue WHERE id = $1 FOR UPDATE;

-- name: DomainForSending :one
SELECT * FROM domains WHERE name = ANY(sqlc.arg(names)::text[])
ORDER BY length(name) DESC
LIMIT 1;

-- name: GetDefaultIPPool :one
SELECT * FROM ip_pools WHERE name = 'default';

-- name: ReapMTAQueue :execrows
UPDATE mta_queue SET state = 'queued'
WHERE state = 'sending' AND next_attempt_at < now();

-- name: ClaimMTAQueue :many
WITH busy AS (
    SELECT pool_id, CASE WHEN mailbox = 'other' THEN recipient_domain ELSE mailbox END AS dest, count(*) AS n
    FROM mta_queue
    WHERE state = 'sending'
    GROUP BY 1, 2
), addresses AS (
    SELECT p.id AS pool_id, greatest(1, count(ips.id)) AS n
    FROM ip_pools p
    LEFT JOIN ips ON ips.pool_id = p.id AND ips.state IN ('warming', 'active') AND ips.reverse_dns_at IS NOT NULL
        AND ips.paused_at IS NULL AND ips.private_address IS NOT NULL
    GROUP BY p.id
), due AS (
    SELECT id, pool_id, mailbox, CASE WHEN mailbox = 'other' THEN recipient_domain ELSE mailbox END AS dest, next_attempt_at
    FROM mta_queue
    WHERE state = 'queued' AND next_attempt_at <= sqlc.arg(now)::timestamptz
        AND NOT EXISTS (SELECT 1 FROM mta_pauses p WHERE p.mailbox = mta_queue.mailbox)
        AND NOT EXISTS (
            SELECT 1 FROM mta_domain_holds h
            WHERE h.sending_domain = mta_queue.sending_domain
                AND h.provider = CASE WHEN mta_queue.mailbox = 'other' THEN mta_queue.recipient_domain ELSE mta_queue.mailbox END
                AND h.until > sqlc.arg(now)::timestamptz
        )
        AND NOT EXISTS (
            SELECT 1 FROM mta_backoffs b
            WHERE b.provider = CASE WHEN mta_queue.mailbox = 'other' THEN mta_queue.recipient_domain ELSE mta_queue.mailbox END
                AND b.until > sqlc.arg(now)::timestamptz AND b.next_send_at > sqlc.arg(now)::timestamptz
        )
        AND NOT EXISTS (
            SELECT 1 FROM busy JOIN addresses a ON a.pool_id = busy.pool_id
            WHERE busy.pool_id = mta_queue.pool_id
                AND busy.dest = CASE WHEN mta_queue.mailbox = 'other' THEN mta_queue.recipient_domain ELSE mta_queue.mailbox END
                AND busy.n >= 2 * a.n * coalesce(
                    (sqlc.arg(connections)::int[])[array_position(sqlc.arg(mailboxes)::text[], mta_queue.mailbox)],
                    sqlc.arg(other_connections)::int
                )
        )
    ORDER BY next_attempt_at
    LIMIT sqlc.arg(scan)
    FOR UPDATE SKIP LOCKED
), ranked AS (
    SELECT due.*, row_number() OVER (PARTITION BY pool_id, dest ORDER BY next_attempt_at) AS r
    FROM due
), allowed AS (
    SELECT ranked.id
    FROM ranked
    LEFT JOIN busy ON busy.pool_id = ranked.pool_id AND busy.dest = ranked.dest
    LEFT JOIN addresses a ON a.pool_id = ranked.pool_id
    WHERE ranked.r + coalesce(busy.n, 0) <= 2 * coalesce(a.n, 1)
        * coalesce(
            (sqlc.arg(connections)::int[])[array_position(sqlc.arg(mailboxes)::text[], ranked.mailbox)],
            sqlc.arg(other_connections)::int
        )
    ORDER BY ranked.next_attempt_at
    LIMIT sqlc.arg(max)
)
UPDATE mta_queue SET state = 'sending', attempts = attempts + 1, next_attempt_at = now() + make_interval(secs => sqlc.arg(lease_seconds)::float8), claim = gen_random_uuid()::text
WHERE id IN (SELECT id FROM allowed)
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
UPDATE mta_queue SET state = 'sending', attempts = attempts + 1, next_attempt_at = now() + make_interval(secs => sqlc.arg(lease_seconds)::float8), claim = gen_random_uuid()::text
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
INSERT INTO ip_sends (ip_id, hour, shard, sent) VALUES ($1, sqlc.arg(hour), pg_backend_pid() % 16, 1)
ON CONFLICT (ip_id, hour, shard) DO UPDATE SET sent = ip_sends.sent + 1;

-- name: SetMessageOrigin :one
UPDATE messages SET source_type = sqlc.narg(source_type), source_id = sqlc.narg(source_id), ip_pool_id = sqlc.arg(ip_pool_id)
WHERE connection_id = $1 AND provider_message_id = $2
RETURNING id;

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

-- name: WaitMTAQueue :exec
UPDATE mta_queue SET state = 'queued', attempts = attempts - 1, next_attempt_at = sqlc.arg(next_attempt_at), last_error = sqlc.arg(last_error)
WHERE id = $1;

-- name: TakeBackoffSlot :execrows
UPDATE mta_backoffs SET next_send_at = sqlc.arg(now)::timestamptz + make_interval(secs => 60.0 / messages_per_minute)
WHERE provider = $1 AND until > sqlc.arg(now)::timestamptz AND next_send_at <= sqlc.arg(now)::timestamptz;

-- name: GetActiveBackoff :one
SELECT * FROM mta_backoffs WHERE provider = $1 AND until > sqlc.arg(now)::timestamptz;

-- name: ListActiveBackoffs :many
SELECT * FROM mta_backoffs WHERE until > sqlc.arg(now)::timestamptz ORDER BY provider;

-- name: RecordThrottle :one
INSERT INTO mta_backoffs AS b (
    provider, mailbox, messages_per_minute, since, changed_at, until, next_send_at,
    reply_code, reply_enhanced, reply_text, remote_mta
) VALUES (
    sqlc.arg(provider), sqlc.arg(mailbox), sqlc.arg(start_rate)::int, sqlc.arg(now)::timestamptz, sqlc.arg(now)::timestamptz,
    sqlc.arg(until)::timestamptz, sqlc.arg(now)::timestamptz + make_interval(secs => 60.0 / sqlc.arg(start_rate)::int),
    sqlc.arg(reply_code), sqlc.arg(reply_enhanced), sqlc.arg(reply_text), sqlc.arg(remote_mta)
)
ON CONFLICT (provider) DO UPDATE SET
    messages_per_minute = CASE
        WHEN b.until <= EXCLUDED.since THEN EXCLUDED.messages_per_minute
        WHEN b.changed_at <= EXCLUDED.since - interval '1 minute' THEN greatest(b.messages_per_minute / 2, 1)
        ELSE b.messages_per_minute
    END,
    since = CASE WHEN b.until <= EXCLUDED.since THEN EXCLUDED.since ELSE b.since END,
    changed_at = CASE
        WHEN b.until <= EXCLUDED.since OR b.changed_at <= EXCLUDED.since - interval '1 minute' THEN EXCLUDED.since
        ELSE b.changed_at
    END,
    until = EXCLUDED.until,
    next_send_at = CASE WHEN b.until <= EXCLUDED.since THEN EXCLUDED.next_send_at ELSE greatest(b.next_send_at, EXCLUDED.next_send_at) END,
    reply_code = EXCLUDED.reply_code, reply_enhanced = EXCLUDED.reply_enhanced,
    reply_text = EXCLUDED.reply_text, remote_mta = EXCLUDED.remote_mta
RETURNING *;

-- name: TakeSendTokens :one
WITH cur AS (
    SELECT least(sqlc.arg(burst)::float8, r.tokens + sqlc.arg(rate)::float8 * greatest(extract(epoch FROM sqlc.arg(now)::timestamptz - r.updated_at), 0)) AS t
    FROM mta_rate r WHERE r.singleton FOR UPDATE
), g AS (
    SELECT t, least(floor(t)::int, sqlc.arg(want)::int) AS granted FROM cur
)
UPDATE mta_rate SET tokens = g.t - g.granted, updated_at = greatest(mta_rate.updated_at, sqlc.arg(now)::timestamptz)
FROM g WHERE mta_rate.singleton
RETURNING g.granted::int;

-- name: ReturnSendTokens :exec
UPDATE mta_rate SET tokens = least(tokens + sqlc.arg(n)::float8, sqlc.arg(burst)::float8) WHERE singleton;

-- name: SourceSendsSince :one
SELECT count(*)::int AS sent, min(created_at)::timestamptz AS oldest FROM messages
WHERE source_type = sqlc.arg(source_type) AND source_id = sqlc.arg(source_id) AND created_at > sqlc.arg(since)::timestamptz;

-- name: HoldMTADomain :exec
INSERT INTO mta_domain_holds AS h (sending_domain, provider, since, until, rule, reply)
VALUES (sqlc.arg(sending_domain), sqlc.arg(provider), sqlc.arg(now)::timestamptz, sqlc.arg(until)::timestamptz, sqlc.arg(rule), sqlc.arg(reply))
ON CONFLICT (sending_domain, provider) DO UPDATE SET
    since = CASE WHEN h.until <= EXCLUDED.since THEN EXCLUDED.since ELSE h.since END,
    until = greatest(h.until, EXCLUDED.until),
    rule = EXCLUDED.rule, reply = EXCLUDED.reply;

-- name: ListActiveDomainHolds :many
SELECT * FROM mta_domain_holds WHERE until > sqlc.arg(now)::timestamptz ORDER BY sending_domain, provider;
