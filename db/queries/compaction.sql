-- name: OldestRollupBucket :one
SELECT min(bucket)::timestamptz AS oldest FROM delivery_rollups WHERE bucket < sqlc.arg(before)::timestamptz;

-- name: MoveDeliveryRollups :execrows
WITH moved AS (
    DELETE FROM delivery_rollups
    WHERE bucket >= sqlc.arg(range_from)::timestamptz AND bucket < sqlc.arg(range_to)::timestamptz
    RETURNING *
)
INSERT INTO delivery_rollups_hourly AS h (hour, mailbox, sending_domain, source_type, source_id, ip_pool, sent, delivered, deferred, returned, complained, returned_recipient, returned_policy, returned_expired, suppressions_added, lat_0, lat_1, lat_2, lat_3, lat_4, lat_5, lat_6, lat_7, lat_8, lat_9, lat_10, lat_11, delivered_tls, attempts_1, attempts_2, attempts_3_5, attempts_6_plus, final)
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
    sum(attempts_6_plus), true
FROM moved
GROUP BY 1, mailbox, sending_domain, source_type, source_id, ip_pool
ON CONFLICT (hour, mailbox, sending_domain, source_type, source_id, ip_pool) DO UPDATE SET
    sent = CASE WHEN h.final THEN h.sent + EXCLUDED.sent ELSE EXCLUDED.sent END,
    delivered = CASE WHEN h.final THEN h.delivered + EXCLUDED.delivered ELSE EXCLUDED.delivered END,
    deferred = CASE WHEN h.final THEN h.deferred + EXCLUDED.deferred ELSE EXCLUDED.deferred END,
    returned = CASE WHEN h.final THEN h.returned + EXCLUDED.returned ELSE EXCLUDED.returned END,
    complained = CASE WHEN h.final THEN h.complained + EXCLUDED.complained ELSE EXCLUDED.complained END,
    returned_recipient = CASE WHEN h.final THEN h.returned_recipient + EXCLUDED.returned_recipient ELSE EXCLUDED.returned_recipient END,
    returned_policy = CASE WHEN h.final THEN h.returned_policy + EXCLUDED.returned_policy ELSE EXCLUDED.returned_policy END,
    returned_expired = CASE WHEN h.final THEN h.returned_expired + EXCLUDED.returned_expired ELSE EXCLUDED.returned_expired END,
    suppressions_added = CASE WHEN h.final THEN h.suppressions_added + EXCLUDED.suppressions_added ELSE EXCLUDED.suppressions_added END,
    lat_0 = CASE WHEN h.final THEN h.lat_0 + EXCLUDED.lat_0 ELSE EXCLUDED.lat_0 END,
    lat_1 = CASE WHEN h.final THEN h.lat_1 + EXCLUDED.lat_1 ELSE EXCLUDED.lat_1 END,
    lat_2 = CASE WHEN h.final THEN h.lat_2 + EXCLUDED.lat_2 ELSE EXCLUDED.lat_2 END,
    lat_3 = CASE WHEN h.final THEN h.lat_3 + EXCLUDED.lat_3 ELSE EXCLUDED.lat_3 END,
    lat_4 = CASE WHEN h.final THEN h.lat_4 + EXCLUDED.lat_4 ELSE EXCLUDED.lat_4 END,
    lat_5 = CASE WHEN h.final THEN h.lat_5 + EXCLUDED.lat_5 ELSE EXCLUDED.lat_5 END,
    lat_6 = CASE WHEN h.final THEN h.lat_6 + EXCLUDED.lat_6 ELSE EXCLUDED.lat_6 END,
    lat_7 = CASE WHEN h.final THEN h.lat_7 + EXCLUDED.lat_7 ELSE EXCLUDED.lat_7 END,
    lat_8 = CASE WHEN h.final THEN h.lat_8 + EXCLUDED.lat_8 ELSE EXCLUDED.lat_8 END,
    lat_9 = CASE WHEN h.final THEN h.lat_9 + EXCLUDED.lat_9 ELSE EXCLUDED.lat_9 END,
    lat_10 = CASE WHEN h.final THEN h.lat_10 + EXCLUDED.lat_10 ELSE EXCLUDED.lat_10 END,
    lat_11 = CASE WHEN h.final THEN h.lat_11 + EXCLUDED.lat_11 ELSE EXCLUDED.lat_11 END,
    delivered_tls = CASE WHEN h.final THEN h.delivered_tls + EXCLUDED.delivered_tls ELSE EXCLUDED.delivered_tls END,
    attempts_1 = CASE WHEN h.final THEN h.attempts_1 + EXCLUDED.attempts_1 ELSE EXCLUDED.attempts_1 END,
    attempts_2 = CASE WHEN h.final THEN h.attempts_2 + EXCLUDED.attempts_2 ELSE EXCLUDED.attempts_2 END,
    attempts_3_5 = CASE WHEN h.final THEN h.attempts_3_5 + EXCLUDED.attempts_3_5 ELSE EXCLUDED.attempts_3_5 END,
    attempts_6_plus = CASE WHEN h.final THEN h.attempts_6_plus + EXCLUDED.attempts_6_plus ELSE EXCLUDED.attempts_6_plus END,
    final = true;

-- name: CopyDeliveryRollups :execrows
INSERT INTO delivery_rollups_hourly AS h (hour, mailbox, sending_domain, source_type, source_id, ip_pool, sent, delivered, deferred, returned, complained, returned_recipient, returned_policy, returned_expired, suppressions_added, lat_0, lat_1, lat_2, lat_3, lat_4, lat_5, lat_6, lat_7, lat_8, lat_9, lat_10, lat_11, delivered_tls, attempts_1, attempts_2, attempts_3_5, attempts_6_plus, final)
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
    sum(attempts_6_plus), false
FROM delivery_rollups
WHERE bucket >= sqlc.arg(range_from)::timestamptz AND bucket < sqlc.arg(range_to)::timestamptz
GROUP BY 1, mailbox, sending_domain, source_type, source_id, ip_pool
ON CONFLICT (hour, mailbox, sending_domain, source_type, source_id, ip_pool) DO UPDATE SET
    sent = EXCLUDED.sent,
    delivered = EXCLUDED.delivered,
    deferred = EXCLUDED.deferred,
    returned = EXCLUDED.returned,
    complained = EXCLUDED.complained,
    returned_recipient = EXCLUDED.returned_recipient,
    returned_policy = EXCLUDED.returned_policy,
    returned_expired = EXCLUDED.returned_expired,
    suppressions_added = EXCLUDED.suppressions_added,
    lat_0 = EXCLUDED.lat_0,
    lat_1 = EXCLUDED.lat_1,
    lat_2 = EXCLUDED.lat_2,
    lat_3 = EXCLUDED.lat_3,
    lat_4 = EXCLUDED.lat_4,
    lat_5 = EXCLUDED.lat_5,
    lat_6 = EXCLUDED.lat_6,
    lat_7 = EXCLUDED.lat_7,
    lat_8 = EXCLUDED.lat_8,
    lat_9 = EXCLUDED.lat_9,
    lat_10 = EXCLUDED.lat_10,
    lat_11 = EXCLUDED.lat_11,
    delivered_tls = EXCLUDED.delivered_tls,
    attempts_1 = EXCLUDED.attempts_1,
    attempts_2 = EXCLUDED.attempts_2,
    attempts_3_5 = EXCLUDED.attempts_3_5,
    attempts_6_plus = EXCLUDED.attempts_6_plus
WHERE NOT h.final;

-- name: GetDeliveryHourlyUntil :one
SELECT coalesce((SELECT delivery_hourly_until FROM rollup_state), '-infinity'::timestamptz)::timestamptz AS until;

-- name: SetDeliveryHourlyUntil :exec
INSERT INTO rollup_state (singleton, delivery_hourly_until) VALUES (true, sqlc.arg(until)::timestamptz)
ON CONFLICT (singleton) DO UPDATE SET delivery_hourly_until = greatest(rollup_state.delivery_hourly_until, EXCLUDED.delivery_hourly_until);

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

-- name: DeleteOldHourlyRollups :execrows
DELETE FROM delivery_rollups_hourly WHERE hour < sqlc.arg(before)::timestamptz;

-- name: DeleteOldHourlyReplyRollups :execrows
DELETE FROM reply_rollups_hourly WHERE hour < sqlc.arg(before)::timestamptz;

-- name: DeleteOldIPRollups :execrows
DELETE FROM ip_rollups WHERE hour < sqlc.arg(before)::timestamptz;

-- name: DeleteOldRequestRollups :execrows
DELETE FROM request_rollups WHERE bucket < sqlc.arg(before)::timestamptz;
