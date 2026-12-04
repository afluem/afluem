-- name: OldestRollupBucket :one
SELECT min(bucket)::timestamptz AS oldest FROM delivery_rollups WHERE bucket < sqlc.arg(before)::timestamptz;

-- name: MoveDeliveryRollups :execrows
WITH moved AS (
    DELETE FROM delivery_rollups
    WHERE bucket >= sqlc.arg(range_from)::timestamptz AND bucket < sqlc.arg(range_to)::timestamptz
    RETURNING *
)
INSERT INTO delivery_rollups_hourly AS h (hour, mailbox, sending_domain, source_type, source_id, ip_pool, sent, delivered, deferred, returned, complained, returned_recipient, returned_policy, returned_expired, suppressions_added, lat_0, lat_1, lat_2, lat_3, lat_4, lat_5, lat_6, lat_7, lat_8, lat_9, lat_10, lat_11, delivered_tls, attempts_1, attempts_2, attempts_3_5, attempts_6_plus)
SELECT date_bin(interval '1 hour', bucket, timestamptz '2000-01-01 00:00:00+00'), mailbox, sending_domain, source_type, source_id, ip_pool,
    sum(sent),
    sum(delivered),
    sum(deferred),
    sum(returned),
    sum(complained),
    sum(returned_recipient),
    sum(returned_policy),
    sum(returned_expired),
    sum(suppressions_added),
    sum(lat_0),
    sum(lat_1),
    sum(lat_2),
    sum(lat_3),
    sum(lat_4),
    sum(lat_5),
    sum(lat_6),
    sum(lat_7),
    sum(lat_8),
    sum(lat_9),
    sum(lat_10),
    sum(lat_11),
    sum(delivered_tls),
    sum(attempts_1),
    sum(attempts_2),
    sum(attempts_3_5),
    sum(attempts_6_plus)
FROM moved
GROUP BY 1, mailbox, sending_domain, source_type, source_id, ip_pool
ON CONFLICT (hour, mailbox, sending_domain, source_type, source_id, ip_pool) DO UPDATE SET
    sent = h.sent + EXCLUDED.sent,
    delivered = h.delivered + EXCLUDED.delivered,
    deferred = h.deferred + EXCLUDED.deferred,
    returned = h.returned + EXCLUDED.returned,
    complained = h.complained + EXCLUDED.complained,
    returned_recipient = h.returned_recipient + EXCLUDED.returned_recipient,
    returned_policy = h.returned_policy + EXCLUDED.returned_policy,
    returned_expired = h.returned_expired + EXCLUDED.returned_expired,
    suppressions_added = h.suppressions_added + EXCLUDED.suppressions_added,
    lat_0 = h.lat_0 + EXCLUDED.lat_0,
    lat_1 = h.lat_1 + EXCLUDED.lat_1,
    lat_2 = h.lat_2 + EXCLUDED.lat_2,
    lat_3 = h.lat_3 + EXCLUDED.lat_3,
    lat_4 = h.lat_4 + EXCLUDED.lat_4,
    lat_5 = h.lat_5 + EXCLUDED.lat_5,
    lat_6 = h.lat_6 + EXCLUDED.lat_6,
    lat_7 = h.lat_7 + EXCLUDED.lat_7,
    lat_8 = h.lat_8 + EXCLUDED.lat_8,
    lat_9 = h.lat_9 + EXCLUDED.lat_9,
    lat_10 = h.lat_10 + EXCLUDED.lat_10,
    lat_11 = h.lat_11 + EXCLUDED.lat_11,
    delivered_tls = h.delivered_tls + EXCLUDED.delivered_tls,
    attempts_1 = h.attempts_1 + EXCLUDED.attempts_1,
    attempts_2 = h.attempts_2 + EXCLUDED.attempts_2,
    attempts_3_5 = h.attempts_3_5 + EXCLUDED.attempts_3_5,
    attempts_6_plus = h.attempts_6_plus + EXCLUDED.attempts_6_plus;

-- name: OldestReplyRollupBucket :one
SELECT min(bucket)::timestamptz AS oldest FROM reply_rollups WHERE bucket < sqlc.arg(before)::timestamptz;

-- name: MoveReplyRollups :execrows
WITH moved AS (
    DELETE FROM reply_rollups
    WHERE bucket >= sqlc.arg(range_from)::timestamptz AND bucket < sqlc.arg(range_to)::timestamptz
    RETURNING *
)
INSERT INTO reply_rollups_hourly AS h (hour, mailbox, sending_domain, code, enhanced, category, attempts, deferred_first, last_seen_at)
SELECT date_bin(interval '1 hour', bucket, timestamptz '2000-01-01 00:00:00+00'), mailbox, sending_domain, code, enhanced, category, sum(attempts), sum(deferred_first), max(last_seen_at)
FROM moved
GROUP BY 1, mailbox, sending_domain, code, enhanced, category
ON CONFLICT (hour, mailbox, sending_domain, code, enhanced, category) DO UPDATE SET
    attempts = h.attempts + EXCLUDED.attempts,
    deferred_first = h.deferred_first + EXCLUDED.deferred_first,
    last_seen_at = greatest(h.last_seen_at, EXCLUDED.last_seen_at);

-- name: DeleteOldSourceRollups :execrows
DELETE FROM source_rollups WHERE bucket < sqlc.arg(before)::timestamptz;

-- name: DeleteOldHourlyRollups :execrows
DELETE FROM delivery_rollups_hourly WHERE hour < sqlc.arg(before)::timestamptz;

-- name: DeleteOldHourlyReplyRollups :execrows
DELETE FROM reply_rollups_hourly WHERE hour < sqlc.arg(before)::timestamptz;

-- name: DeleteOldIPRollups :execrows
DELETE FROM ip_rollups WHERE hour < sqlc.arg(before)::timestamptz;
