-- name: QueueDepth :one
WITH sending AS (
    SELECT count(*)::bigint AS messages, min(created_at) AS oldest FROM mta_queue WHERE state = 'sending'
)
SELECT
    greatest(pg_stat_get_live_tuples('mta_queue'::regclass) - s.messages, 0)::bigint AS queued,
    coalesce(extract(epoch FROM sqlc.arg(now)::timestamptz - (SELECT min(q.created_at) FROM mta_queue q WHERE q.state = 'queued')), 0)::float8 AS queued_oldest_seconds,
    s.messages AS sending,
    coalesce(extract(epoch FROM sqlc.arg(now)::timestamptz - s.oldest), 0)::float8 AS sending_oldest_seconds
FROM sending s;

-- name: WebhookBacklog :one
SELECT count(*)::bigint AS deliveries,
    coalesce(extract(epoch FROM sqlc.arg(now)::timestamptz - min(created_at)), 0)::float8 AS oldest_seconds
FROM webhook_deliveries
WHERE state IN ('queued', 'sending');

-- name: IPMetrics :many
SELECT public_address::text AS address, state, warmup_started_at
FROM ips
WHERE public_address IS NOT NULL
ORDER BY public_address;

-- name: IPBlocklistMetrics :many
SELECT i.public_address::text AS address, b.zone, b.listed
FROM ip_blocklists b
JOIN ips i ON i.id = b.ip_id
WHERE i.public_address IS NOT NULL
ORDER BY i.public_address, b.zone;
