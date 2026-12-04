-- name: AddRollup :exec
INSERT INTO delivery_rollups AS r (bucket, mailbox, sending_domain, source_type, source_id, ip_pool, shard, sent, delivered, deferred, returned, complained, returned_recipient, returned_policy, returned_expired, suppressions_added, lat_0, lat_1, lat_2, lat_3, lat_4, lat_5, lat_6, lat_7, lat_8, lat_9, lat_10, lat_11, delivered_tls, attempts_1, attempts_2, attempts_3_5, attempts_6_plus)
VALUES (sqlc.arg(bucket)::timestamptz, sqlc.arg(mailbox), sqlc.arg(sending_domain), sqlc.arg(source_type), sqlc.arg(source_id), sqlc.arg(ip_pool), pg_backend_pid() % 16, sqlc.arg(sent), sqlc.arg(delivered), sqlc.arg(deferred), sqlc.arg(returned), sqlc.arg(complained), sqlc.arg(returned_recipient), sqlc.arg(returned_policy), sqlc.arg(returned_expired), sqlc.arg(suppressions_added), sqlc.arg(lat_0), sqlc.arg(lat_1), sqlc.arg(lat_2), sqlc.arg(lat_3), sqlc.arg(lat_4), sqlc.arg(lat_5), sqlc.arg(lat_6), sqlc.arg(lat_7), sqlc.arg(lat_8), sqlc.arg(lat_9), sqlc.arg(lat_10), sqlc.arg(lat_11), sqlc.arg(delivered_tls), sqlc.arg(attempts_1), sqlc.arg(attempts_2), sqlc.arg(attempts_3_5), sqlc.arg(attempts_6_plus))
ON CONFLICT (bucket, mailbox, sending_domain, source_type, source_id, ip_pool, shard) DO UPDATE SET
    delivered_tls = r.delivered_tls + EXCLUDED.delivered_tls,
    attempts_1 = r.attempts_1 + EXCLUDED.attempts_1,
    attempts_2 = r.attempts_2 + EXCLUDED.attempts_2,
    attempts_3_5 = r.attempts_3_5 + EXCLUDED.attempts_3_5,
    attempts_6_plus = r.attempts_6_plus + EXCLUDED.attempts_6_plus,
    sent = r.sent + EXCLUDED.sent,
    delivered = r.delivered + EXCLUDED.delivered,
    deferred = r.deferred + EXCLUDED.deferred,
    returned = r.returned + EXCLUDED.returned,
    complained = r.complained + EXCLUDED.complained,
    returned_recipient = r.returned_recipient + EXCLUDED.returned_recipient,
    returned_policy = r.returned_policy + EXCLUDED.returned_policy,
    returned_expired = r.returned_expired + EXCLUDED.returned_expired,
    suppressions_added = r.suppressions_added + EXCLUDED.suppressions_added,
    lat_0 = r.lat_0 + EXCLUDED.lat_0,
    lat_1 = r.lat_1 + EXCLUDED.lat_1,
    lat_2 = r.lat_2 + EXCLUDED.lat_2,
    lat_3 = r.lat_3 + EXCLUDED.lat_3,
    lat_4 = r.lat_4 + EXCLUDED.lat_4,
    lat_5 = r.lat_5 + EXCLUDED.lat_5,
    lat_6 = r.lat_6 + EXCLUDED.lat_6,
    lat_7 = r.lat_7 + EXCLUDED.lat_7,
    lat_8 = r.lat_8 + EXCLUDED.lat_8,
    lat_9 = r.lat_9 + EXCLUDED.lat_9,
    lat_10 = r.lat_10 + EXCLUDED.lat_10,
    lat_11 = r.lat_11 + EXCLUDED.lat_11;

-- name: ListRollups :many
SELECT bucket, mailbox, sending_domain,
    sum(sent)::bigint AS sent, sum(delivered)::bigint AS delivered, sum(deferred)::bigint AS deferred,
    sum(returned)::bigint AS returned, sum(complained)::bigint AS complained,
    sum(returned_recipient)::bigint AS returned_recipient, sum(returned_policy)::bigint AS returned_policy,
    sum(returned_expired)::bigint AS returned_expired, sum(suppressions_added)::bigint AS suppressions_added,
    sum(lat_0)::bigint AS lat_0, sum(lat_1)::bigint AS lat_1, sum(lat_2)::bigint AS lat_2, sum(lat_3)::bigint AS lat_3,
    sum(lat_4)::bigint AS lat_4, sum(lat_5)::bigint AS lat_5, sum(lat_6)::bigint AS lat_6, sum(lat_7)::bigint AS lat_7,
    sum(lat_8)::bigint AS lat_8, sum(lat_9)::bigint AS lat_9, sum(lat_10)::bigint AS lat_10, sum(lat_11)::bigint AS lat_11,
    sum(delivered_tls)::bigint AS delivered_tls, sum(attempts_1)::bigint AS attempts_1, sum(attempts_2)::bigint AS attempts_2,
    sum(attempts_3_5)::bigint AS attempts_3_5, sum(attempts_6_plus)::bigint AS attempts_6_plus
FROM delivery_rollups
WHERE bucket >= sqlc.arg(range_from)::timestamptz AND bucket < sqlc.arg(range_to)::timestamptz
GROUP BY bucket, mailbox, sending_domain
ORDER BY bucket, mailbox, sending_domain;

-- name: RollupGroups :many
SELECT date_bin(make_interval(secs => sqlc.arg(slot_seconds)::float8), bucket, sqlc.arg(range_from)::timestamptz)::timestamptz AS slot,
    mailbox, sending_domain,
    sum(sent)::bigint AS sent, sum(delivered)::bigint AS delivered, sum(deferred)::bigint AS deferred,
    sum(returned)::bigint AS returned, sum(complained)::bigint AS complained,
    sum(returned_recipient)::bigint AS returned_recipient, sum(returned_policy)::bigint AS returned_policy,
    sum(returned_expired)::bigint AS returned_expired, sum(suppressions_added)::bigint AS suppressions_added,
    sum(lat_0)::bigint AS lat_0, sum(lat_1)::bigint AS lat_1, sum(lat_2)::bigint AS lat_2, sum(lat_3)::bigint AS lat_3,
    sum(lat_4)::bigint AS lat_4, sum(lat_5)::bigint AS lat_5, sum(lat_6)::bigint AS lat_6, sum(lat_7)::bigint AS lat_7,
    sum(lat_8)::bigint AS lat_8, sum(lat_9)::bigint AS lat_9, sum(lat_10)::bigint AS lat_10, sum(lat_11)::bigint AS lat_11,
    sum(delivered_tls)::bigint AS delivered_tls, sum(attempts_1)::bigint AS attempts_1, sum(attempts_2)::bigint AS attempts_2,
    sum(attempts_3_5)::bigint AS attempts_3_5, sum(attempts_6_plus)::bigint AS attempts_6_plus
FROM delivery_rollups
WHERE bucket >= sqlc.arg(range_from)::timestamptz AND bucket < sqlc.arg(range_to)::timestamptz
    AND (cardinality(sqlc.arg(mailboxes)::text[]) = 0 OR mailbox = ANY(sqlc.arg(mailboxes)::text[]))
    AND (cardinality(sqlc.arg(sending_domains)::text[]) = 0 OR sending_domain = ANY(sqlc.arg(sending_domains)::text[]))
GROUP BY 1, mailbox, sending_domain
ORDER BY 1, mailbox, sending_domain;

-- name: RollupBucketSent :many
SELECT bucket, sum(sent)::bigint AS sent
FROM delivery_rollups
WHERE bucket >= sqlc.arg(range_from)::timestamptz AND bucket < sqlc.arg(range_to)::timestamptz
    AND (cardinality(sqlc.arg(mailboxes)::text[]) = 0 OR mailbox = ANY(sqlc.arg(mailboxes)::text[]))
    AND (cardinality(sqlc.arg(sending_domains)::text[]) = 0 OR sending_domain = ANY(sqlc.arg(sending_domains)::text[]))
GROUP BY bucket
ORDER BY bucket;
