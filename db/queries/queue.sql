-- name: QueueWaiting :many
WITH waiting AS (
    SELECT lower(split_part(m.recipient, '@', 2)) AS domain, COALESCE(m.sending_domain, '') AS sending_domain,
        true AS attempted, false AS own, m.created_at
    FROM messages m
    WHERE m.state = 'deferred'
    UNION ALL
    SELECT lower(split_part(o.recipient, '@', 2)), lower(COALESCE(substring(s.from_address FROM '@([^>[:space:]]+)'), '')),
        o.attempts > 0, true, o.created_at
    FROM outbox o
    JOIN sends s ON s.id = o.send_id
    WHERE o.state IN ('queued', 'retry', 'sending')
)
SELECT domain::text AS domain, attempted::boolean AS attempted,
    width_bucket(extract(epoch FROM sqlc.arg(now)::timestamptz - created_at)::float8, sqlc.arg(age_bounds)::float8[])::integer AS age_bucket,
    count(*) AS waiting,
    count(*) FILTER (WHERE own AND created_at < sqlc.arg(expiring_before)::timestamptz) AS expiring,
    min(created_at)::timestamptz AS oldest
FROM waiting
WHERE cardinality(sqlc.arg(sending_domains)::text[]) = 0 OR sending_domain = ANY(sqlc.arg(sending_domains)::text[])
GROUP BY 1, 2, 3;
