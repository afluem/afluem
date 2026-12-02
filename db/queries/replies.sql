-- name: AddReplyRollup :exec
INSERT INTO reply_rollups AS r (bucket, mailbox, sending_domain, code, enhanced, category, shard, attempts, deferred_first, last_seen_at)
VALUES ($1, $2, $3, $4, $5, $6, pg_backend_pid() % 16, 1, sqlc.arg(deferred_first), sqlc.arg(at))
ON CONFLICT (bucket, mailbox, sending_domain, code, enhanced, category, shard) DO UPDATE SET
    attempts = r.attempts + 1,
    deferred_first = r.deferred_first + EXCLUDED.deferred_first,
    last_seen_at = GREATEST(r.last_seen_at, EXCLUDED.last_seen_at);

-- name: DeferredWithCategory :one
SELECT EXISTS (
    SELECT 1 FROM delivery_events
    WHERE connection_id = $1 AND provider_message_id = $2 AND recipient = $3
        AND type = 'deferred' AND category = sqlc.arg(category)::text AND occurred_at <= sqlc.arg(before)::timestamptz
);

-- name: ReplyGroups :many
SELECT code, enhanced, category, mailbox,
    sum(attempts)::bigint AS attempts, sum(deferred_first)::bigint AS deferred_first, max(last_seen_at)::timestamptz AS last_seen_at
FROM reply_rollups
WHERE bucket >= sqlc.arg(range_from)::timestamptz AND bucket < sqlc.arg(range_to)::timestamptz
    AND code >= sqlc.arg(code_from)::integer AND code <= sqlc.arg(code_to)::integer
    AND (cardinality(sqlc.arg(mailboxes)::text[]) = 0 OR mailbox = ANY(sqlc.arg(mailboxes)::text[]))
    AND (cardinality(sqlc.arg(sending_domains)::text[]) = 0 OR sending_domain = ANY(sqlc.arg(sending_domains)::text[]))
GROUP BY code, enhanced, category, mailbox;

-- name: ReplySamples :many
SELECT replace(e.reply_text, e.recipient, '<recipient>')::text AS text, count(*) AS count, max(e.occurred_at)::timestamptz AS last_seen_at
FROM (
    SELECT reply_text, recipient, occurred_at FROM delivery_events
    WHERE reply_code = sqlc.arg(code)::integer AND reply_enhanced = sqlc.arg(enhanced)::text
        AND occurred_at >= sqlc.arg(range_from)::timestamptz AND occurred_at < sqlc.arg(range_to)::timestamptz
        AND reply_text IS NOT NULL
    ORDER BY occurred_at DESC
    LIMIT 1000
) e
GROUP BY 1
ORDER BY count(*) DESC, 1
LIMIT sqlc.arg(row_limit);

-- name: LateDeferredBounce :one
SELECT b.reply_code::integer AS code, COALESCE(b.reply_enhanced, '')::text AS enhanced, b.occurred_at, COALESCE(b.identity, '')::text AS identity
FROM delivery_events b
WHERE b.connection_id = $1 AND b.provider_message_id = $2 AND b.recipient = $3
    AND b.type IN ('bounced', 'rejected') AND b.reply_code IS NOT NULL
    AND b.category = sqlc.arg(category)::text AND b.occurred_at >= sqlc.arg(deferred_at)::timestamptz
    AND NOT EXISTS (
        SELECT 1 FROM delivery_events d
        WHERE d.connection_id = b.connection_id AND d.provider_message_id = b.provider_message_id AND d.recipient = b.recipient
            AND d.type = 'deferred' AND d.category = sqlc.arg(category)::text AND d.key <> sqlc.arg(key)::text
    )
ORDER BY b.occurred_at
LIMIT 1;

-- name: AddDeferredFirst :exec
INSERT INTO reply_rollups AS r (bucket, mailbox, sending_domain, code, enhanced, category, shard, attempts, deferred_first, last_seen_at)
VALUES ($1, $2, $3, $4, $5, $6, pg_backend_pid() % 16, 0, 1, sqlc.arg(at))
ON CONFLICT (bucket, mailbox, sending_domain, code, enhanced, category, shard) DO UPDATE SET
    deferred_first = r.deferred_first + 1,
    last_seen_at = GREATEST(r.last_seen_at, EXCLUDED.last_seen_at);
