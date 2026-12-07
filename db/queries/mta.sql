-- name: InsertMTAQueue :one
INSERT INTO mta_queue (id, recipient, recipient_domain, mailbox, destination, mail_from, sending_domain, pool_id, body_id, next_attempt_at, created_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, CASE WHEN sqlc.arg(first)::boolean THEN 'epoch'::timestamptz ELSE now() END, now())
RETURNING id, recipient, recipient_domain, mail_from, sending_domain, pool_id, state, attempts, next_attempt_at, created_at;

-- name: DomainForSending :one
SELECT * FROM domains WHERE name = ANY(sqlc.arg(names)::text[])
ORDER BY length(name) DESC
LIMIT 1;

-- name: GetDefaultIPPool :one
SELECT * FROM ip_pools WHERE name = 'default';

-- name: ReapMTAQueue :execrows
UPDATE mta_queue SET state = 'queued'
WHERE state = 'sending' AND next_attempt_at < now();

-- name: ReadyMTALanes :many
WITH RECURSIVE mine AS (
    SELECT pool_id, count(*)::int AS addresses FROM ips
    WHERE node_id = sqlc.arg(node)::text AND state IN ('warming', 'active') AND reverse_dns_at IS NOT NULL
        AND paused_at IS NULL AND private_address IS NOT NULL
    GROUP BY pool_id
), cursors AS (
    SELECT unnest(sqlc.arg(after_pools)::uuid[]) AS pool_id, unnest(sqlc.arg(after_destinations)::text[]) AS destination,
        unnest(sqlc.arg(after_sending_domains)::text[]) AS sending_domain
), head AS (
    SELECT DISTINCT h.pool_id, h.destination, h.sending_domain
    FROM mine m CROSS JOIN LATERAL (
        SELECT q.pool_id, q.destination, q.sending_domain FROM mta_queue q
        WHERE q.state = 'queued' AND q.pool_id = m.pool_id AND q.next_attempt_at <= now()
        ORDER BY q.next_attempt_at
        LIMIT sqlc.arg(head)::int
    ) h
), walk AS (
    SELECT m.pool_id, l.destination, l.sending_domain, 1 AS step
    FROM mine m
    LEFT JOIN cursors c ON c.pool_id = m.pool_id
    CROSS JOIN LATERAL (
        SELECT q.destination, q.sending_domain FROM mta_queue q
        WHERE q.state = 'queued' AND q.pool_id = m.pool_id
            AND (q.destination, q.sending_domain) > (coalesce(c.destination, ''), coalesce(c.sending_domain, ''))
        ORDER BY q.destination, q.sending_domain
        LIMIT 1
    ) l
    UNION ALL
    SELECT w.pool_id, l.destination, l.sending_domain, w.step + 1
    FROM walk w CROSS JOIN LATERAL (
        SELECT q.destination, q.sending_domain FROM mta_queue q
        WHERE q.state = 'queued' AND q.pool_id = w.pool_id AND (q.destination, q.sending_domain) > (w.destination, w.sending_domain)
        ORDER BY q.destination, q.sending_domain
        LIMIT 1
    ) l
    WHERE w.step < sqlc.arg(walk)::int
), lanes AS (
    SELECT pool_id, destination, sending_domain, bool_or(walked) AS walked
    FROM (
        SELECT pool_id, destination, sending_domain, true AS walked FROM walk
        UNION ALL
        SELECT pool_id, destination, sending_domain, false FROM head
    ) u
    GROUP BY 1, 2, 3
), busy AS (
    SELECT pool_id, destination, count(*)::int AS n FROM mta_queue
    WHERE state = 'sending' AND node_id = sqlc.arg(node)::text
    GROUP BY 1, 2
)
SELECT l.pool_id, l.destination::text AS destination, l.sending_domain::text AS sending_domain, l.walked::boolean AS walked,
    m.addresses, coalesce(b.n, 0)::int AS sending,
    coalesce(d.due, 0)::int AS due, d.due_at::timestamptz AS due_at, coalesce(d.mailbox, '')::text AS mailbox,
    (EXISTS (SELECT 1 FROM mta_pauses p WHERE p.mailbox = d.mailbox)
        OR EXISTS (SELECT 1 FROM mta_domain_holds h WHERE h.sending_domain = l.sending_domain AND h.provider = l.destination AND h.until > now())
    )::boolean AS held
FROM lanes l
JOIN mine m ON m.pool_id = l.pool_id
LEFT JOIN busy b ON b.pool_id = l.pool_id AND b.destination = l.destination
LEFT JOIN LATERAL (
    SELECT count(*) AS due, min(s.next_attempt_at) AS due_at, min(s.mailbox) AS mailbox FROM (
        SELECT q.next_attempt_at, q.mailbox FROM mta_queue q
        WHERE q.state = 'queued' AND q.pool_id = l.pool_id AND q.destination = l.destination AND q.sending_domain = l.sending_domain
            AND q.next_attempt_at <= now()
        ORDER BY q.next_attempt_at
        LIMIT sqlc.arg(max)::int
    ) s
) d ON true
ORDER BY l.pool_id, l.destination, l.sending_domain;

-- name: ClaimMTAQueue :many
WITH want AS (
    SELECT unnest(sqlc.arg(pools)::uuid[]) AS pool_id, unnest(sqlc.arg(destinations)::text[]) AS destination,
        unnest(sqlc.arg(sending_domains)::text[]) AS sending_domain, unnest(sqlc.arg(counts)::int[]) AS n
), picked AS (
    SELECT r.id FROM want w CROSS JOIN LATERAL (
        SELECT q.id FROM mta_queue q
        WHERE q.state = 'queued' AND q.pool_id = w.pool_id AND q.destination = w.destination AND q.sending_domain = w.sending_domain
            AND q.next_attempt_at <= now()
        ORDER BY q.next_attempt_at
        LIMIT w.n
        FOR UPDATE SKIP LOCKED
    ) r
    LIMIT sqlc.arg(max)::int
)
UPDATE mta_queue SET state = 'sending', attempts = mta_queue.attempts + 1, next_attempt_at = now() + make_interval(secs => sqlc.arg(lease_seconds)::float8),
    claim = gen_random_uuid()::text, node_id = sqlc.arg(node)::text
FROM picked
WHERE mta_queue.id = picked.id
RETURNING mta_queue.*;

-- name: ExpiredMTAQueue :many
SELECT * FROM mta_queue
WHERE state = 'queued' AND created_at < now() - make_interval(secs => sqlc.arg(after_seconds)::float8)
ORDER BY created_at
LIMIT sqlc.arg(max)
FOR UPDATE SKIP LOCKED;

-- name: RescheduleMTAQueue :one
UPDATE mta_queue SET state = 'queued', next_attempt_at = now() + make_interval(secs => sqlc.arg(delay_seconds)::float8), last_error = sqlc.arg(last_error)
WHERE id = $1
RETURNING next_attempt_at;

-- name: DeleteMTAQueue :exec
DELETE FROM mta_queue WHERE id = ANY(sqlc.arg(ids)::uuid[]);

-- name: LockMTAQueueRows :many
SELECT * FROM mta_queue WHERE id = ANY(sqlc.arg(ids)::uuid[]) ORDER BY id FOR UPDATE;


-- name: ListSendingIPs :many
SELECT * FROM ips
WHERE pool_id = $1 AND state IN ('warming', 'active') AND reverse_dns_at IS NOT NULL AND paused_at IS NULL AND private_address IS NOT NULL
ORDER BY public_address;

-- name: ListNodeSendingIPs :many
SELECT * FROM ips
WHERE pool_id = $1 AND state IN ('warming', 'active') AND reverse_dns_at IS NOT NULL AND paused_at IS NULL AND private_address IS NOT NULL
    AND node_id = sqlc.arg(node)::text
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
UPDATE mta_queue SET next_attempt_at = now()
WHERE state = 'queued' AND mailbox = sqlc.arg(mailbox) AND attempts > 0 AND next_attempt_at > now();

-- name: InsertMTASessions :copyfrom
INSERT INTO mta_sessions (message_id, started_at, mx, ip, tls, reply_code, reply_enhanced, reply_category, reply_text, duration_ms, next_attempt_at, transcript)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12);

-- name: ListMTASessions :many
SELECT * FROM mta_sessions WHERE message_id = $1 ORDER BY started_at, id;

-- name: GetLocalMessage :one
SELECT m.* FROM messages m
JOIN provider_connections c ON c.id = m.connection_id
WHERE c.provider = 'afluem' AND m.provider_message_id = $1;

-- name: GetLocalMessageByID :one
SELECT m.* FROM messages m
JOIN provider_connections c ON c.id = m.connection_id
WHERE c.provider = 'afluem' AND m.id = $1;

-- name: LockIP :one
SELECT id FROM ips WHERE id = $1 FOR UPDATE;

-- name: IPSentSince :one
SELECT coalesce(sum(sent), 0)::bigint FROM ip_sends WHERE ip_id = $1 AND hour >= sqlc.arg(since)::timestamptz;

-- name: AddIPSend :exec
INSERT INTO ip_sends (ip_id, hour, shard, sent) VALUES ($1, sqlc.arg(hour), pg_backend_pid() % 16, sqlc.arg(sent))
ON CONFLICT (ip_id, hour, shard) DO UPDATE SET sent = ip_sends.sent + EXCLUDED.sent;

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
UPDATE mta_queue SET state = 'queued', attempts = attempts - 1, next_attempt_at = now() + make_interval(secs => sqlc.arg(delay_seconds)::float8), last_error = sqlc.arg(last_error)
WHERE id = $1;

-- name: TakeSendTokens :one
WITH cur AS (
    SELECT least(sqlc.arg(burst)::float8, r.tokens + sqlc.arg(rate)::float8 * greatest(extract(epoch FROM now() - r.updated_at), 0)) AS t
    FROM mta_rate r WHERE r.singleton FOR UPDATE
), g AS (
    SELECT t, least(floor(t)::int, sqlc.arg(want)::int) AS granted FROM cur
)
UPDATE mta_rate SET tokens = g.t - g.granted, updated_at = greatest(mta_rate.updated_at, now())
FROM g WHERE mta_rate.singleton
RETURNING g.granted::int;

-- name: ReturnSendTokens :exec
UPDATE mta_rate SET tokens = least(tokens + sqlc.arg(n)::float8, sqlc.arg(burst)::float8) WHERE singleton;

-- name: TakeSourceHour :one
INSERT INTO source_hours AS s (source_type, source_id, hour, sent) VALUES (sqlc.arg(source_type), sqlc.arg(source_id), sqlc.arg(hour), sqlc.arg(n)::int)
ON CONFLICT (source_type, source_id, hour) DO UPDATE SET sent = s.sent + EXCLUDED.sent
WHERE s.sent + EXCLUDED.sent <= sqlc.arg(max)::int
RETURNING sent;

-- name: GetSourceHour :one
SELECT coalesce((SELECT sent FROM source_hours WHERE source_type = sqlc.arg(source_type) AND source_id = sqlc.arg(source_id) AND hour = sqlc.arg(hour)), 0)::int;

-- name: ReturnSourceHour :exec
UPDATE source_hours SET sent = greatest(sent - sqlc.arg(n)::int, 0)
WHERE source_type = sqlc.arg(source_type) AND source_id = sqlc.arg(source_id) AND hour = sqlc.arg(hour);

-- name: HoldMTADomain :exec
INSERT INTO mta_domain_holds AS h (sending_domain, provider, since, until, rule, reply)
VALUES (sqlc.arg(sending_domain), sqlc.arg(provider), now(), now() + make_interval(secs => sqlc.arg(pause_seconds)::float8), sqlc.arg(rule), sqlc.arg(reply))
ON CONFLICT (sending_domain, provider) DO UPDATE SET
    since = CASE WHEN h.until <= EXCLUDED.since THEN EXCLUDED.since ELSE h.since END,
    until = greatest(h.until, EXCLUDED.until),
    rule = EXCLUDED.rule, reply = EXCLUDED.reply;

-- name: InsertMTABody :exec
INSERT INTO mta_bodies (id, raw, track_host, track_opens, track_clicks) VALUES ($1, $2, $3, $4, $5);

-- name: GetMTABodies :many
SELECT * FROM mta_bodies WHERE id = ANY(sqlc.arg(ids)::uuid[]);

-- name: ListSendingDomains :many
SELECT * FROM domains WHERE name = ANY(sqlc.arg(names)::text[]);
