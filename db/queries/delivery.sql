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

-- name: InsertDeliveryEvent :execrows
INSERT INTO delivery_events (
    connection_id, key, source, type, provider_message_id, recipient, occurred_at,
    reply_code, reply_enhanced, reply_text, remote_mta,
    bounce_type, bounce_subtype, feedback_type,
    failure, category, retry, suppression, classification_code, rules_version,
    region, identity, configuration_set
) VALUES (
    $1, $2, $3, $4, $5, $6, $7,
    $8, $9, $10, $11,
    $12, $13, $14,
    $15, $16, $17, $18, $19, $20,
    $21, $22, $23
)
ON CONFLICT (connection_id, key) DO NOTHING;

-- name: InsertMessage :execrows
INSERT INTO messages (connection_id, provider_message_id, recipient, state, external, first_event_at, last_event_at, mailbox)
VALUES ($1, $2, $3, $4, $5, sqlc.arg(event_at), sqlc.arg(event_at), sqlc.arg(mailbox))
ON CONFLICT (connection_id, provider_message_id, recipient) DO NOTHING;

-- name: GetMessageForUpdate :one
SELECT * FROM messages
WHERE connection_id = $1 AND provider_message_id = $2 AND recipient = $3
FOR UPDATE;

-- name: UpdateMessageState :exec
UPDATE messages SET
    state = $2,
    first_event_at = LEAST(first_event_at, sqlc.arg(event_at)),
    last_event_at = GREATEST(last_event_at, sqlc.arg(event_at))
WHERE id = $1;

-- name: GetMessage :one
SELECT * FROM messages
WHERE connection_id = $1 AND provider_message_id = $2 AND recipient = $3;

-- name: FillMessageMail :exec
UPDATE messages SET
    from_address = COALESCE(from_address, sqlc.narg(from_address)),
    subject = COALESCE(subject, sqlc.narg(subject)),
    header_message_id = COALESCE(header_message_id, sqlc.narg(header_message_id)),
    sent_at = COALESCE(sent_at, sqlc.narg(sent_at)),
    headers = COALESCE(headers, sqlc.narg(headers)),
    region = COALESCE(region, sqlc.narg(region)),
    identity = COALESCE(identity, sqlc.narg(identity)),
    configuration_set = COALESCE(configuration_set, sqlc.narg(configuration_set)),
    sending_domain = COALESCE(sending_domain, sqlc.narg(sending_domain))
WHERE connection_id = $1 AND provider_message_id = $2 AND recipient = $3;

-- name: SetMessageReply :exec
UPDATE messages SET
    last_reply_code = sqlc.arg(code),
    last_reply_enhanced = sqlc.narg(enhanced),
    last_reply_category = sqlc.narg(category),
    last_reply_at = sqlc.arg(at)
WHERE connection_id = $1 AND provider_message_id = $2 AND recipient = $3
    AND (last_reply_at IS NULL OR last_reply_at <= sqlc.arg(at));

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
