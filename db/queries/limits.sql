-- name: SendingSessions :many
SELECT CASE WHEN mailbox = 'other' THEN recipient_domain ELSE mailbox END::text AS provider, mailbox, count(*)::int AS sessions
FROM mta_queue WHERE state = 'sending'
GROUP BY 1, 2;

-- name: DeliveredSinceByDomain :many
SELECT split_part(e.recipient, '@', 2)::text AS domain, count(*)::int AS sent
FROM delivery_events e JOIN provider_connections c ON c.id = e.connection_id
WHERE c.provider = 'afluem' AND e.occurred_at > sqlc.arg(since)::timestamptz AND e.type <> 'accepted'
GROUP BY 1;

-- name: APIKeySendsSince :many
SELECT k.id, k.name, k.messages_per_hour,
    (SELECT count(*) FROM messages m
     WHERE m.source_type = 'api_key' AND m.source_id = k.id::text AND m.created_at > sqlc.arg(since)::timestamptz)::int AS sent
FROM api_keys k
WHERE k.revoked_at IS NULL
ORDER BY k.created_at, k.id;
