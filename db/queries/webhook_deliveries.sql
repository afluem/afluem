-- name: FanOutWebhookEvent :execrows
WITH ev AS (
    SELECT e.id FROM delivery_events e WHERE e.connection_id = sqlc.arg(connection_id) AND e.key = sqlc.arg(key)
), m AS (
    SELECT x.id FROM messages x
    WHERE x.connection_id = sqlc.arg(connection_id) AND x.provider_message_id = sqlc.arg(provider_message_id) AND x.recipient = sqlc.arg(recipient)
)
INSERT INTO webhook_deliveries (webhook_id, event_id, event_type, message_id, payload, next_attempt_at, expires_at, created_at)
SELECT w.id, ev.id, sqlc.arg(event_type)::text, m.id,
    jsonb_build_object(
        'type', sqlc.arg(event_type)::text,
        'timestamp', sqlc.arg(occurred_at)::timestamptz,
        'data', sqlc.arg(data)::jsonb || jsonb_build_object('event_id', ev.id::text, 'message_id', m.id)
    ),
    sqlc.arg(now)::timestamptz, sqlc.arg(expires_at)::timestamptz, sqlc.arg(now)::timestamptz
FROM webhooks w CROSS JOIN ev LEFT JOIN m ON true
WHERE w.disabled_at IS NULL AND w.events && ARRAY['message.*', sqlc.arg(event_type)::text]
ON CONFLICT (webhook_id, event_id) DO NOTHING;

-- name: ReapWebhookDeliveries :execrows
UPDATE webhook_deliveries SET state = 'queued'
WHERE state = 'sending' AND next_attempt_at < now();

-- name: ClaimWebhookDeliveries :many
UPDATE webhook_deliveries d SET state = 'sending', next_attempt_at = now() + make_interval(secs => sqlc.arg(lease_seconds)::float8)
WHERE d.id IN (
    SELECT x.id FROM webhook_deliveries x JOIN webhooks w ON w.id = x.webhook_id
    WHERE x.state = 'queued' AND x.next_attempt_at <= sqlc.arg(now)::timestamptz AND w.disabled_at IS NULL
    ORDER BY x.next_attempt_at
    LIMIT sqlc.arg(max)
    FOR UPDATE OF x SKIP LOCKED
)
RETURNING d.*;

-- name: GetWebhookForDelivery :one
SELECT * FROM webhooks WHERE id = $1;

-- name: InsertWebhookAttempt :exec
INSERT INTO webhook_attempts (
    delivery_id, number, started_at, duration_ms, response_code, error, redelivered, retry_after_seconds,
    request_headers, response_status, response_headers, response_body
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12);

-- name: FinishWebhookDelivery :exec
UPDATE webhook_deliveries SET
    state = sqlc.arg(state), attempts = sqlc.arg(attempts), next_attempt_at = sqlc.arg(next_attempt_at),
    response_code = sqlc.narg(response_code), duration_ms = sqlc.arg(duration_ms)
WHERE id = $1;

-- name: DisableFailingWebhook :exec
UPDATE webhooks SET disabled_at = sqlc.arg(at), disabled_reason = 'failing'
WHERE id = $1 AND disabled_at IS NULL;

-- name: ExpireWebhookDeliveries :execrows
UPDATE webhook_deliveries SET state = 'failed'
WHERE id IN (
    SELECT x.id FROM webhook_deliveries x
    WHERE x.state = 'queued' AND x.expires_at <= sqlc.arg(now)::timestamptz
    LIMIT 500
);

-- name: DeleteOldWebhookDeliveries :execrows
DELETE FROM webhook_deliveries WHERE id IN (
    SELECT x.id FROM webhook_deliveries x WHERE x.created_at < sqlc.arg(before)::timestamptz LIMIT 1000
);

-- name: LockWebhookDelivery :one
SELECT * FROM webhook_deliveries WHERE id = $1 FOR UPDATE;

-- name: WebhookStats :many
SELECT webhook_id,
    count(*)::int AS deliveries,
    count(*) FILTER (WHERE state = 'delivered')::int AS delivered,
    max(created_at)::timestamptz AS last_delivery_at
FROM webhook_deliveries
WHERE created_at >= sqlc.arg(since)::timestamptz
GROUP BY webhook_id;

-- name: CountWebhookDeliveries :one
SELECT count(*) FROM webhook_deliveries
WHERE webhook_id = $1 AND created_at >= sqlc.arg(since)::timestamptz
    AND (cardinality(sqlc.arg(states)::text[]) = 0 OR state = ANY(sqlc.arg(states)::text[]));

-- name: ListWebhookDeliveries :many
SELECT * FROM webhook_deliveries
WHERE webhook_id = $1 AND created_at >= sqlc.arg(since)::timestamptz
    AND (cardinality(sqlc.arg(states)::text[]) = 0 OR state = ANY(sqlc.arg(states)::text[]))
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg(row_limit) OFFSET sqlc.arg(row_offset);

-- name: GetWebhookDelivery :one
SELECT * FROM webhook_deliveries WHERE id = $1 AND webhook_id = $2;

-- name: ListWebhookAttempts :many
SELECT * FROM webhook_attempts WHERE delivery_id = $1 ORDER BY number;

-- name: CountScheduledWebhookAttempts :one
SELECT count(*)::int FROM webhook_attempts WHERE delivery_id = $1 AND NOT redelivered;
