-- name: CreateProviderSetup :one
INSERT INTO provider_setups (provider, external_id)
VALUES ($1, $2)
RETURNING *;

-- name: GetProviderSetup :one
SELECT * FROM provider_setups
WHERE id = $1 AND disconnected_at IS NULL;

-- name: ListConnectedProviderSetups :many
SELECT * FROM provider_setups
WHERE disconnected_at IS NULL AND verified_at IS NOT NULL AND queue_url IS NOT NULL
ORDER BY created_at, id;

-- name: CountAccountConnections :one
SELECT count(*) FROM provider_setups
WHERE account_id = $1 AND id <> $2 AND disconnected_at IS NULL AND verified_at IS NOT NULL;

-- name: VerifyProviderSetup :exec
UPDATE provider_setups SET
    credentials = $2,
    role_arn = $3,
    account_id = $4,
    regions = $5,
    verified_at = now(),
    next_check_at = now() + make_interval(secs => sqlc.arg(every_seconds)::double precision)
WHERE id = $1 AND disconnected_at IS NULL;

-- name: SetProviderEventStream :exec
UPDATE provider_setups SET
    event_route = $2,
    queue_url = $3,
    configuration_sets = $4,
    event_destinations = $5,
    messages_in_queue = $6,
    queue_polled_at = now()
WHERE id = $1 AND disconnected_at IS NULL;

-- name: InsertProviderConnection :exec
INSERT INTO provider_connections (id, provider, account_id, region, role_arn, external_id, queue_url)
VALUES ($1, $2, $3, $4, $5, $6, $7);

-- name: SetProviderQueueDepth :exec
UPDATE provider_setups SET messages_in_queue = $2, queue_polled_at = now()
WHERE id = $1;

-- name: DisconnectProviderSetup :execrows
UPDATE provider_setups SET disconnected_at = now()
WHERE id = $1 AND disconnected_at IS NULL;

-- name: ClaimDueProviderChecks :many
UPDATE provider_setups SET
    next_check_at = now() + make_interval(secs => sqlc.arg(every_seconds)::double precision)
WHERE id IN (
    SELECT s.id FROM provider_setups s
    WHERE s.disconnected_at IS NULL AND s.verified_at IS NOT NULL
        AND (s.next_check_at IS NULL OR s.next_check_at <= now())
    ORDER BY s.next_check_at NULLS FIRST
    LIMIT sqlc.arg(batch)
    FOR UPDATE SKIP LOCKED
)
RETURNING *;

-- name: PostponeProviderCheck :exec
UPDATE provider_setups SET
    next_check_at = now() + make_interval(secs => sqlc.arg(every_seconds)::double precision)
WHERE id = $1;

-- name: InsertProviderCheckRun :one
INSERT INTO provider_check_runs (connection_id, trigger, passed, checks)
VALUES ($1, $2, $3, $4)
RETURNING *;

-- name: ListProviderCheckRuns :many
SELECT * FROM provider_check_runs
WHERE connection_id = $1
ORDER BY ran_at DESC, id DESC
LIMIT $2;

-- name: LatestProviderCheckRuns :many
SELECT DISTINCT ON (connection_id) * FROM provider_check_runs
WHERE connection_id = ANY(sqlc.arg(ids)::uuid[])
ORDER BY connection_id, ran_at DESC, id DESC;

-- name: UpsertProviderRegionHealth :exec
INSERT INTO provider_region_health (
    connection_id, region, production, sending_enabled, enforcement_status,
    sent_last_24h, max_24h_send, max_send_rate, bounce_rate, complaint_rate, identities, checked_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, COALESCE(sqlc.narg(identities)::jsonb, '[]'), now())
ON CONFLICT (connection_id, region) DO UPDATE SET
    production = EXCLUDED.production,
    sending_enabled = EXCLUDED.sending_enabled,
    enforcement_status = EXCLUDED.enforcement_status,
    sent_last_24h = EXCLUDED.sent_last_24h,
    max_24h_send = EXCLUDED.max_24h_send,
    max_send_rate = EXCLUDED.max_send_rate,
    bounce_rate = COALESCE(EXCLUDED.bounce_rate, provider_region_health.bounce_rate),
    complaint_rate = COALESCE(EXCLUDED.complaint_rate, provider_region_health.complaint_rate),
    identities = COALESCE(EXCLUDED.identities, provider_region_health.identities),
    checked_at = EXCLUDED.checked_at;

-- name: SetProviderRegionRates :exec
UPDATE provider_region_health SET bounce_rate = $3, complaint_rate = $4
WHERE connection_id = $1 AND region = $2;

-- name: DeleteProviderRegionHealthOutside :exec
DELETE FROM provider_region_health
WHERE connection_id = $1 AND NOT (region = ANY(sqlc.arg(regions)::text[]));

-- name: ListProviderRegionHealth :many
SELECT * FROM provider_region_health
WHERE connection_id = ANY(sqlc.arg(ids)::uuid[])
ORDER BY connection_id, region;

-- name: ProviderRegionRates :many
SELECT
    region::text AS region,
    count(DISTINCT (provider_message_id, recipient)) AS messages,
    count(DISTINCT (provider_message_id, recipient)) FILTER (WHERE type = 'bounced' AND bounce_type = 'Permanent') AS bounced,
    count(DISTINCT (provider_message_id, recipient)) FILTER (WHERE type = 'complained') AS complained
FROM delivery_events
WHERE connection_id = $1 AND region IS NOT NULL AND occurred_at >= sqlc.arg(since)
GROUP BY region;

-- name: LastProviderEventAt :one
SELECT max(occurred_at)::timestamptz FROM delivery_events
WHERE connection_id = $1 AND region = $2;

-- name: ProviderStreamStats :one
SELECT
    (SELECT count(*) FROM delivery_events e WHERE e.connection_id = $1 AND e.occurred_at >= sqlc.arg(since)) AS events_24h,
    (SELECT f.received_at FROM delivery_events f WHERE f.connection_id = $1 ORDER BY f.id LIMIT 1)::timestamptz AS first_event_at;

-- name: LatestDeliveryEvents :many
SELECT * FROM delivery_events
WHERE connection_id = $1
ORDER BY id DESC
LIMIT $2;

-- name: ProviderMessageOutcomes :one
SELECT
    count(*) FILTER (WHERE state IN ('delivered', 'unsubscribed', 'complained')) AS delivered,
    count(*) FILTER (WHERE state IN ('accepted', 'deferred')) AS deferred,
    count(*) FILTER (WHERE state IN ('bounced', 'rejected')) AS returned
FROM messages
WHERE connection_id = $1;

-- name: FailingChecksSince :many
SELECT r.connection_id, min(r.ran_at)::timestamptz AS since
FROM provider_check_runs r
WHERE r.connection_id = ANY(sqlc.arg(ids)::uuid[]) AND NOT r.passed
    AND r.ran_at > COALESCE((
        SELECT max(p.ran_at) FROM provider_check_runs p WHERE p.connection_id = r.connection_id AND p.passed
    ), '-infinity'::timestamptz)
GROUP BY r.connection_id;
