-- name: SetDomainTracking :one
UPDATE domains SET open_tracking = sqlc.arg(open_tracking), click_tracking = sqlc.arg(click_tracking), tracking_subdomain = sqlc.arg(tracking_subdomain)
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: DeleteDomainRecord :exec
DELETE FROM domain_records WHERE domain_id = sqlc.arg(domain_id) AND kind = sqlc.arg(kind);

-- name: DomainTrackingVerified :one
SELECT EXISTS (
    SELECT 1 FROM domain_records WHERE domain_id = sqlc.arg(domain_id) AND kind = 'tracking' AND state = 'verified'
);

-- name: ListTrackingHosts :many
SELECT (d.tracking_subdomain || '.' || d.name)::text AS host
FROM domains d JOIN domain_records r ON r.domain_id = d.id AND r.kind = 'tracking' AND r.state = 'verified'
WHERE d.open_tracking OR d.click_tracking
ORDER BY 1;

-- name: ClaimTrackingEvents :many
SELECT id, at, queue_id, type, link, url, user_agent, ip, machine
FROM tracking_events
WHERE processed_at IS NULL
ORDER BY at, id
LIMIT sqlc.arg(max)
FOR UPDATE SKIP LOCKED;

-- name: MarkTrackingEventsProcessed :exec
UPDATE tracking_events SET processed_at = sqlc.arg(now)::timestamptz
WHERE at >= sqlc.arg(from_at)::timestamptz AND at <= sqlc.arg(to_at)::timestamptz AND id = ANY(sqlc.arg(ids)::bigint[]);

-- name: TrackedMessages :many
SELECT m.id, m.provider_message_id, m.recipient, m.from_address, m.subject, m.header_message_id,
    coalesce(m.sending_domain, '')::text AS sending_domain, coalesce(m.source_type, '')::text AS source_type, coalesce(m.source_id, '')::text AS source_id
FROM messages m JOIN provider_connections c ON c.id = m.connection_id AND c.provider = 'afluem'
WHERE m.id = ANY(sqlc.arg(ids)::uuid[])
UNION ALL
SELECT m.id, m.provider_message_id, m.recipient, m.from_address, m.subject, m.header_message_id,
    coalesce(m.sending_domain, '')::text AS sending_domain, coalesce(m.source_type, '')::text AS source_type, coalesce(m.source_id, '')::text AS source_id
FROM messages m JOIN provider_connections c ON c.id = m.connection_id AND c.provider = 'afluem'
WHERE m.provider_message_id = ANY(sqlc.arg(legacy)::text[]);

-- name: LockMessageEngagement :many
SELECT * FROM message_engagement WHERE message_id = ANY(sqlc.arg(ids)::uuid[]) FOR UPDATE;

-- name: UpsertMessageEngagement :exec
INSERT INTO message_engagement (message_id, opens, clicks, machine_opens, machine_clicks, opened_at, clicked_at, last_event_at)
VALUES (sqlc.arg(message_id), sqlc.arg(opens), sqlc.arg(clicks), sqlc.arg(machine_opens), sqlc.arg(machine_clicks), sqlc.arg(opened_at), sqlc.arg(clicked_at), sqlc.arg(last_event_at))
ON CONFLICT (message_id) DO UPDATE SET
    opens = EXCLUDED.opens, clicks = EXCLUDED.clicks, machine_opens = EXCLUDED.machine_opens, machine_clicks = EXCLUDED.machine_clicks,
    opened_at = EXCLUDED.opened_at, clicked_at = EXCLUDED.clicked_at, last_event_at = EXCLUDED.last_event_at;

-- name: AddEngagementRollup :exec
INSERT INTO engagement_rollups (hour, sending_domain, source_type, source_id, opens, unique_opens, machine_opens, clicks, unique_clicks, machine_clicks)
VALUES (sqlc.arg(hour), sqlc.arg(sending_domain), sqlc.arg(source_type), sqlc.arg(source_id), sqlc.arg(opens), sqlc.arg(unique_opens), sqlc.arg(machine_opens), sqlc.arg(clicks), sqlc.arg(unique_clicks), sqlc.arg(machine_clicks))
ON CONFLICT (hour, sending_domain, source_type, source_id) DO UPDATE SET
    opens = engagement_rollups.opens + EXCLUDED.opens,
    unique_opens = engagement_rollups.unique_opens + EXCLUDED.unique_opens,
    machine_opens = engagement_rollups.machine_opens + EXCLUDED.machine_opens,
    clicks = engagement_rollups.clicks + EXCLUDED.clicks,
    unique_clicks = engagement_rollups.unique_clicks + EXCLUDED.unique_clicks,
    machine_clicks = engagement_rollups.machine_clicks + EXCLUDED.machine_clicks;

-- name: FanOutTrackingEvent :execrows
INSERT INTO webhook_deliveries (webhook_id, event_id, event_type, message_id, payload, next_attempt_at, expires_at, created_at)
SELECT w.id, sqlc.arg(event_id)::bigint, sqlc.arg(event_type)::text, sqlc.arg(message_id)::uuid,
    jsonb_build_object(
        'type', sqlc.arg(event_type)::text,
        'timestamp', sqlc.arg(occurred_at)::timestamptz,
        'data', sqlc.arg(data)::jsonb || jsonb_build_object('event_id', sqlc.arg(event_id)::bigint::text, 'message_id', sqlc.arg(message_id)::uuid)
    ),
    sqlc.arg(now)::timestamptz, sqlc.arg(expires_at)::timestamptz, sqlc.arg(now)::timestamptz
FROM webhooks w
WHERE w.disabled_at IS NULL AND w.events && ARRAY['message.*', sqlc.arg(event_type)::text] AND w.format = ANY(sqlc.arg(formats)::text[])
ON CONFLICT (webhook_id, event_id) DO NOTHING;

-- name: ListMessageTrackingEvents :many
SELECT id, at, type, link, url, user_agent, ip, machine
FROM tracking_events
WHERE queue_id = sqlc.arg(queue_id)
ORDER BY at DESC, id DESC
LIMIT sqlc.arg(max);

-- name: MessageTrackingCounts :one
SELECT count(*) FILTER (WHERE type = 'opened')::bigint AS opens,
    count(*) FILTER (WHERE type = 'clicked')::bigint AS clicks,
    min(at) FILTER (WHERE type = 'opened' AND machine IS NULL)::timestamptz AS opened_at,
    min(at) FILTER (WHERE type = 'clicked' AND machine IS NULL)::timestamptz AS clicked_at
FROM tracking_events
WHERE queue_id = sqlc.arg(queue_id);

-- name: DeleteEngagementRollups :execrows
DELETE FROM engagement_rollups WHERE hour < sqlc.arg(before)::timestamptz;

-- name: EngagementReport :many
SELECT date_bin(make_interval(secs => sqlc.arg(slot_seconds)::float8), hour, sqlc.arg(range_from)::timestamptz)::timestamptz AS slot,
    (CASE WHEN sqlc.arg(by_domain)::boolean THEN sending_domain ELSE '' END)::text AS sending_domain,
    (CASE WHEN sqlc.arg(by_source)::boolean THEN source_type ELSE '' END)::text AS source_type,
    (CASE WHEN sqlc.arg(by_source)::boolean THEN source_id ELSE '' END)::text AS source_id,
    sum(opens)::bigint AS opens, sum(unique_opens)::bigint AS unique_opens, sum(machine_opens)::bigint AS machine_opens,
    sum(clicks)::bigint AS clicks, sum(unique_clicks)::bigint AS unique_clicks, sum(machine_clicks)::bigint AS machine_clicks
FROM engagement_rollups
WHERE hour >= sqlc.arg(range_from)::timestamptz AND hour < sqlc.arg(range_to)::timestamptz
    AND (cardinality(sqlc.arg(sending_domains)::text[]) = 0 OR sending_domain = ANY(sqlc.arg(sending_domains)::text[]))
    AND (cardinality(sqlc.arg(source_ids)::text[]) = 0 OR source_id = ANY(sqlc.arg(source_ids)::text[]))
GROUP BY 1, 2, 3, 4;
