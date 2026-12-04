-- name: InsertSend :one
INSERT INTO sends (key, connection_id, version, subject, html, text, from_address, reply_to, topic, scheduled_at, local_time)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
ON CONFLICT (key) DO NOTHING
RETURNING id;

-- name: GetSendByKey :one
SELECT * FROM sends WHERE key = $1;

-- name: GetSend :one
SELECT * FROM sends WHERE id = $1;

-- name: EnqueueRecipients :many
INSERT INTO outbox (connection_id, send_id, recipient, merge, unsubscribe_url, headers, next_attempt_at)
SELECT sqlc.arg(connection_id), sqlc.arg(send_id), r.recipient, r.merge, NULLIF(r.unsubscribe_url, ''), r.headers, r.next_attempt_at
FROM jsonb_to_recordset(sqlc.arg(recipients)::jsonb)
    AS r (recipient text, merge jsonb, unsubscribe_url text, headers jsonb, next_attempt_at timestamptz)
CROSS JOIN (SELECT topic FROM sends WHERE sends.id = sqlc.arg(send_id)) AS snd
WHERE NOT EXISTS (
    SELECT 1 FROM suppression_records s
    WHERE lower(s.recipient) = r.recipient
        AND s.tenant = ANY(sqlc.arg(tenants)::text[])
        AND s.revoked_at IS NULL
        AND (s.expires_at IS NULL OR s.expires_at > now())
        AND (s.topic = '*' OR (s.topic = '*marketing' AND snd.topic IS NOT NULL) OR s.topic = snd.topic)
)
ON CONFLICT (send_id, recipient) DO NOTHING
RETURNING id, recipient;

-- name: CountSuppressed :one
SELECT count(DISTINCT lower(s.recipient)) FROM suppression_records s
WHERE lower(s.recipient) = ANY(sqlc.arg(addresses)::text[])
    AND s.tenant = ANY(sqlc.arg(tenants)::text[])
    AND s.revoked_at IS NULL
    AND (s.expires_at IS NULL OR s.expires_at > now())
    AND (s.topic = '*' OR (s.topic = '*marketing' AND sqlc.narg(topic)::text IS NOT NULL) OR s.topic = sqlc.narg(topic)::text);

-- name: ListSendConnections :many
SELECT * FROM provider_connections
WHERE disconnected_at IS NULL AND mode = 'send'
ORDER BY created_at, id;

-- name: LockSendConnection :one
SELECT * FROM provider_connections WHERE id = $1 FOR UPDATE;

-- name: SetSendTokens :exec
UPDATE provider_connections SET send_tokens = $2, send_tokens_at = $3 WHERE id = $1;

-- name: ClaimOutbox :many
WITH due AS (
    SELECT o.id FROM outbox o
    WHERE o.connection_id = sqlc.arg(connection_id)
      AND o.state IN ('queued', 'retry')
      AND o.next_attempt_at <= sqlc.arg(now)
    ORDER BY o.next_attempt_at
    LIMIT sqlc.arg(max)
    FOR UPDATE SKIP LOCKED
)
UPDATE outbox SET state = 'sending', attempts = outbox.attempts + 1, claimed_at = now()
FROM due WHERE outbox.id = due.id
RETURNING outbox.*;

-- name: ReleaseOutbox :exec
UPDATE outbox SET
    state = CASE WHEN attempts <= 1 THEN 'queued' ELSE 'retry' END,
    attempts = attempts - 1,
    claimed_at = NULL,
    next_attempt_at = $2
WHERE id = $1 AND state = 'sending';

-- name: MarkAccepted :execrows
UPDATE outbox SET
    state = 'accepted',
    provider_message_id = $2,
    last_reply_code = $3,
    last_reply_enhanced = $4,
    last_reply_text = $5,
    last_error = NULL,
    claimed_at = NULL,
    finished_at = sqlc.arg(at)
WHERE id = $1 AND state = 'sending';

-- name: MarkFailed :execrows
UPDATE outbox SET
    state = 'failed',
    last_reply_code = $2,
    last_reply_enhanced = $3,
    last_reply_text = $4,
    last_error = $5,
    claimed_at = NULL,
    finished_at = sqlc.arg(at)
WHERE id = $1 AND state = 'sending';

-- name: MarkRetry :execrows
UPDATE outbox SET
    state = 'retry',
    last_reply_code = $2,
    last_reply_enhanced = $3,
    last_reply_text = $4,
    last_error = $5,
    claimed_at = NULL,
    next_attempt_at = $6
WHERE id = $1 AND state = 'sending';

-- name: ReapSending :execrows
UPDATE outbox SET state = 'retry', claimed_at = NULL, next_attempt_at = sqlc.arg(now)
WHERE state = 'sending' AND claimed_at < now() - make_interval(secs => sqlc.arg(lease_seconds)::float8);

-- name: UpsertSentMessage :exec
INSERT INTO messages (connection_id, provider_message_id, recipient, state, external, first_event_at, last_event_at, outbox_id,
    from_address, subject, header_message_id, sent_at, headers, identity, mailbox, sending_domain,
    last_reply_code, last_reply_enhanced, last_reply_at)
VALUES ($1, $2, $3, 'accepted', false, sqlc.arg(at), sqlc.arg(at), sqlc.arg(outbox_id),
    sqlc.narg(from_address), sqlc.narg(subject), sqlc.narg(header_message_id), sqlc.arg(at), sqlc.narg(headers), sqlc.narg(identity),
    sqlc.arg(mailbox), sqlc.arg(sending_domain), sqlc.narg(reply_code), sqlc.narg(reply_enhanced), sqlc.arg(at))
ON CONFLICT (connection_id, provider_message_id, recipient) DO UPDATE SET
    external = false,
    outbox_id = EXCLUDED.outbox_id,
    first_event_at = LEAST(messages.first_event_at, EXCLUDED.first_event_at),
    from_address = EXCLUDED.from_address,
    subject = EXCLUDED.subject,
    header_message_id = EXCLUDED.header_message_id,
    sent_at = EXCLUDED.sent_at,
    headers = EXCLUDED.headers,
    identity = COALESCE(EXCLUDED.identity, messages.identity),
    mailbox = EXCLUDED.mailbox,
    sending_domain = EXCLUDED.sending_domain,
    last_reply_code = COALESCE(messages.last_reply_code, EXCLUDED.last_reply_code),
    last_reply_enhanced = COALESCE(messages.last_reply_enhanced, EXCLUDED.last_reply_enhanced),
    last_reply_at = COALESCE(messages.last_reply_at, EXCLUDED.last_reply_at);

-- name: ConnectionRates :one
SELECT
    (SELECT count(*) FROM messages m
     WHERE m.connection_id = sqlc.arg(connection_id) AND m.first_event_at >= sqlc.arg(since))::bigint AS sent,
    (SELECT count(DISTINCT (e.provider_message_id, e.recipient)) FROM delivery_events e
     WHERE e.connection_id = sqlc.arg(connection_id) AND e.occurred_at >= sqlc.arg(since) AND e.type = 'bounced')::bigint AS bounced,
    (SELECT count(DISTINCT (e.provider_message_id, e.recipient)) FROM delivery_events e
     WHERE e.connection_id = sqlc.arg(connection_id) AND e.occurred_at >= sqlc.arg(since) AND e.type = 'complained')::bigint AS complained;

-- name: PauseSendConnection :execrows
UPDATE provider_connections SET send_paused_at = sqlc.arg(at), send_paused_reason = sqlc.arg(reason)
WHERE id = sqlc.arg(id) AND send_paused_at IS NULL;
