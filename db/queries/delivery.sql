-- name: CreateProviderConnection :one
INSERT INTO provider_connections (provider, account_id, region, role_arn, external_id, queue_url)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: DisconnectProviderConnection :exec
UPDATE provider_connections SET disconnected_at = now()
WHERE id = $1 AND disconnected_at IS NULL;

-- name: ListActiveProviderConnections :many
SELECT * FROM provider_connections
WHERE disconnected_at IS NULL AND provider <> 'afluem'
ORDER BY created_at, id;

-- name: InsertDeliveryEvent :one
INSERT INTO delivery_events (
    connection_id, key, source, type, provider_message_id, recipient, occurred_at,
    reply_code, reply_enhanced, reply_text,
    bounce_type, feedback_type,
    failure, category, retry, suppression, rules_version,
    region, identity, configuration_set, message_id
) VALUES (
    $1, $2, $3, $4, $5, $6, $7,
    $8, $9, $10,
    $11, $12,
    $13, $14, $15, $16, $17,
    $18, $19, $20, sqlc.arg(message_id)
)
ON CONFLICT (connection_id, key, message_id) DO NOTHING
RETURNING id;

-- name: InsertMessage :execrows
INSERT INTO messages (
    id, connection_id, provider_message_id, recipient, state, external, first_event_at, last_event_at, mailbox,
    from_address, subject, header_message_id, sent_at, headers, region, identity, configuration_set, sending_domain,
    last_reply_code, last_reply_enhanced, last_reply_category, last_reply_at, source_type, source_id, ip_pool_id
) VALUES (
    sqlc.arg(id), sqlc.arg(connection_id), sqlc.arg(provider_message_id), sqlc.arg(recipient), sqlc.arg(state), sqlc.arg(external),
    sqlc.arg(event_at), sqlc.arg(event_at), sqlc.arg(mailbox),
    sqlc.narg(from_address), sqlc.narg(subject), sqlc.narg(header_message_id), sqlc.narg(sent_at), sqlc.narg(headers),
    sqlc.narg(region), sqlc.narg(identity), sqlc.narg(configuration_set), sqlc.narg(sending_domain),
    sqlc.narg(reply_code), sqlc.narg(reply_enhanced), sqlc.narg(reply_category), sqlc.narg(reply_at),
    sqlc.narg(source_type), sqlc.narg(source_id), sqlc.narg(ip_pool_id)
)
ON CONFLICT (id) DO NOTHING;

-- name: GetMessageForUpdate :one
SELECT * FROM messages WHERE id = $1 FOR UPDATE;

-- name: LockMessageKey :exec
SELECT pg_advisory_xact_lock(hashtextextended(sqlc.arg(key)::text, 0));

-- name: FindMessage :one
SELECT id FROM messages
WHERE provider_message_id = sqlc.arg(provider_message_id) AND connection_id = sqlc.arg(connection_id) AND recipient = sqlc.arg(recipient)
LIMIT 1;

-- name: UpdateMessage :exec
UPDATE messages SET
    state = sqlc.arg(state),
    first_event_at = LEAST(first_event_at, sqlc.arg(event_at)),
    last_event_at = GREATEST(last_event_at, sqlc.arg(event_at)),
    from_address = COALESCE(from_address, sqlc.narg(from_address)),
    subject = COALESCE(subject, sqlc.narg(subject)),
    header_message_id = COALESCE(header_message_id, sqlc.narg(header_message_id)),
    sent_at = COALESCE(sent_at, sqlc.narg(sent_at)),
    headers = COALESCE(headers, sqlc.narg(headers)),
    region = COALESCE(region, sqlc.narg(region)),
    identity = COALESCE(identity, sqlc.narg(identity)),
    configuration_set = COALESCE(configuration_set, sqlc.narg(configuration_set)),
    sending_domain = COALESCE(sending_domain, sqlc.narg(sending_domain)),
    last_reply_code = CASE WHEN sqlc.narg(reply_at)::timestamptz >= coalesce(last_reply_at, '-infinity') THEN sqlc.narg(reply_code)::integer ELSE last_reply_code END,
    last_reply_enhanced = CASE WHEN sqlc.narg(reply_at)::timestamptz >= coalesce(last_reply_at, '-infinity') THEN sqlc.narg(reply_enhanced)::text ELSE last_reply_enhanced END,
    last_reply_category = CASE WHEN sqlc.narg(reply_at)::timestamptz >= coalesce(last_reply_at, '-infinity') THEN sqlc.narg(reply_category)::text ELSE last_reply_category END,
    last_reply_at = CASE WHEN sqlc.narg(reply_at)::timestamptz >= coalesce(last_reply_at, '-infinity') THEN sqlc.narg(reply_at)::timestamptz ELSE last_reply_at END
WHERE id = sqlc.arg(id);

-- name: EnsureLocalConnection :one
WITH inserted AS (
    INSERT INTO provider_connections (provider) VALUES ('afluem')
    ON CONFLICT (provider) WHERE provider = 'afluem' DO NOTHING
    RETURNING id
)
SELECT id FROM inserted
UNION ALL
SELECT id FROM provider_connections WHERE provider = 'afluem'
LIMIT 1;
