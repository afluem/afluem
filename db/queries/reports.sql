-- name: DeliveryReport :many
SELECT date_bin(make_interval(secs => sqlc.arg(slot_seconds)::float8), r.t, sqlc.arg(range_from)::timestamptz)::timestamptz AS slot,
    (CASE WHEN sqlc.arg(by_provider)::boolean THEN mailbox ELSE '' END)::text AS mailbox,
    (CASE WHEN sqlc.arg(by_domain)::boolean THEN sending_domain ELSE '' END)::text AS sending_domain,
    (CASE WHEN sqlc.arg(by_source)::boolean THEN source_type ELSE '' END)::text AS source_type,
    (CASE WHEN sqlc.arg(by_source)::boolean THEN source_id ELSE '' END)::text AS source_id,
    (CASE WHEN sqlc.arg(by_pool)::boolean THEN ip_pool ELSE '' END)::text AS ip_pool,
    sum(sent)::bigint AS sent,
    sum(delivered)::bigint AS delivered,
    sum(deferred)::bigint AS deferred,
    sum(returned)::bigint AS returned,
    sum(complained)::bigint AS complained,
    sum(returned_recipient)::bigint AS returned_recipient,
    sum(returned_policy)::bigint AS returned_policy,
    sum(returned_expired)::bigint AS returned_expired,
    sum(suppressions_added)::bigint AS suppressions_added,
    sum(lat_0)::bigint AS lat_0,
    sum(lat_1)::bigint AS lat_1,
    sum(lat_2)::bigint AS lat_2,
    sum(lat_3)::bigint AS lat_3,
    sum(lat_4)::bigint AS lat_4,
    sum(lat_5)::bigint AS lat_5,
    sum(lat_6)::bigint AS lat_6,
    sum(lat_7)::bigint AS lat_7,
    sum(lat_8)::bigint AS lat_8,
    sum(lat_9)::bigint AS lat_9,
    sum(lat_10)::bigint AS lat_10,
    sum(lat_11)::bigint AS lat_11,
    sum(delivered_tls)::bigint AS delivered_tls,
    sum(attempts_1)::bigint AS attempts_1,
    sum(attempts_2)::bigint AS attempts_2,
    sum(attempts_3_5)::bigint AS attempts_3_5,
    sum(attempts_6_plus)::bigint AS attempts_6_plus
FROM (
    SELECT bucket AS t, mailbox, sending_domain, source_type, source_id, ip_pool, sent, delivered, deferred, returned, complained, returned_recipient, returned_policy, returned_expired, suppressions_added, lat_0, lat_1, lat_2, lat_3, lat_4, lat_5, lat_6, lat_7, lat_8, lat_9, lat_10, lat_11, delivered_tls, attempts_1, attempts_2, attempts_3_5, attempts_6_plus
    FROM delivery_rollups
    WHERE bucket >= greatest(sqlc.arg(range_from)::timestamptz, sqlc.arg(hourly_until)::timestamptz) AND bucket < sqlc.arg(range_to)::timestamptz
        AND (cardinality(sqlc.arg(mailboxes)::text[]) = 0 OR mailbox = ANY(sqlc.arg(mailboxes)::text[]))
        AND (cardinality(sqlc.arg(sending_domains)::text[]) = 0 OR sending_domain = ANY(sqlc.arg(sending_domains)::text[]))
        AND (cardinality(sqlc.arg(source_ids)::text[]) = 0 OR source_id = ANY(sqlc.arg(source_ids)::text[]))
        AND (cardinality(sqlc.arg(ip_pools)::text[]) = 0 OR ip_pool = ANY(sqlc.arg(ip_pools)::text[]))
    UNION ALL
    SELECT hour AS t, mailbox, sending_domain, source_type, source_id, ip_pool, sent, delivered, deferred, returned, complained, returned_recipient, returned_policy, returned_expired, suppressions_added, lat_0, lat_1, lat_2, lat_3, lat_4, lat_5, lat_6, lat_7, lat_8, lat_9, lat_10, lat_11, delivered_tls, attempts_1, attempts_2, attempts_3_5, attempts_6_plus
    FROM delivery_rollups_hourly
    WHERE hour >= sqlc.arg(range_from)::timestamptz AND hour < sqlc.arg(range_to)::timestamptz AND (final OR hour < sqlc.arg(hourly_until)::timestamptz)
        AND (cardinality(sqlc.arg(mailboxes)::text[]) = 0 OR mailbox = ANY(sqlc.arg(mailboxes)::text[]))
        AND (cardinality(sqlc.arg(sending_domains)::text[]) = 0 OR sending_domain = ANY(sqlc.arg(sending_domains)::text[]))
        AND (cardinality(sqlc.arg(source_ids)::text[]) = 0 OR source_id = ANY(sqlc.arg(source_ids)::text[]))
        AND (cardinality(sqlc.arg(ip_pools)::text[]) = 0 OR ip_pool = ANY(sqlc.arg(ip_pools)::text[]))
) r
GROUP BY 1, 2, 3, 4, 5, 6;

-- name: DeliveryReportFiveMinutes :many
SELECT date_bin(make_interval(secs => sqlc.arg(slot_seconds)::float8), r.t, sqlc.arg(range_from)::timestamptz)::timestamptz AS slot,
    (CASE WHEN sqlc.arg(by_provider)::boolean THEN mailbox ELSE '' END)::text AS mailbox,
    (CASE WHEN sqlc.arg(by_domain)::boolean THEN sending_domain ELSE '' END)::text AS sending_domain,
    (CASE WHEN sqlc.arg(by_source)::boolean THEN source_type ELSE '' END)::text AS source_type,
    (CASE WHEN sqlc.arg(by_source)::boolean THEN source_id ELSE '' END)::text AS source_id,
    (CASE WHEN sqlc.arg(by_pool)::boolean THEN ip_pool ELSE '' END)::text AS ip_pool,
    sum(sent)::bigint AS sent,
    sum(delivered)::bigint AS delivered,
    sum(deferred)::bigint AS deferred,
    sum(returned)::bigint AS returned,
    sum(complained)::bigint AS complained,
    sum(returned_recipient)::bigint AS returned_recipient,
    sum(returned_policy)::bigint AS returned_policy,
    sum(returned_expired)::bigint AS returned_expired,
    sum(suppressions_added)::bigint AS suppressions_added,
    sum(lat_0)::bigint AS lat_0,
    sum(lat_1)::bigint AS lat_1,
    sum(lat_2)::bigint AS lat_2,
    sum(lat_3)::bigint AS lat_3,
    sum(lat_4)::bigint AS lat_4,
    sum(lat_5)::bigint AS lat_5,
    sum(lat_6)::bigint AS lat_6,
    sum(lat_7)::bigint AS lat_7,
    sum(lat_8)::bigint AS lat_8,
    sum(lat_9)::bigint AS lat_9,
    sum(lat_10)::bigint AS lat_10,
    sum(lat_11)::bigint AS lat_11,
    sum(delivered_tls)::bigint AS delivered_tls,
    sum(attempts_1)::bigint AS attempts_1,
    sum(attempts_2)::bigint AS attempts_2,
    sum(attempts_3_5)::bigint AS attempts_3_5,
    sum(attempts_6_plus)::bigint AS attempts_6_plus
FROM (
    SELECT bucket AS t, mailbox, sending_domain, source_type, source_id, ip_pool, sent, delivered, deferred, returned, complained, returned_recipient, returned_policy, returned_expired, suppressions_added, lat_0, lat_1, lat_2, lat_3, lat_4, lat_5, lat_6, lat_7, lat_8, lat_9, lat_10, lat_11, delivered_tls, attempts_1, attempts_2, attempts_3_5, attempts_6_plus
    FROM delivery_rollups
    WHERE bucket >= sqlc.arg(range_from)::timestamptz AND bucket < sqlc.arg(range_to)::timestamptz
        AND (cardinality(sqlc.arg(mailboxes)::text[]) = 0 OR mailbox = ANY(sqlc.arg(mailboxes)::text[]))
        AND (cardinality(sqlc.arg(sending_domains)::text[]) = 0 OR sending_domain = ANY(sqlc.arg(sending_domains)::text[]))
        AND (cardinality(sqlc.arg(source_ids)::text[]) = 0 OR source_id = ANY(sqlc.arg(source_ids)::text[]))
        AND (cardinality(sqlc.arg(ip_pools)::text[]) = 0 OR ip_pool = ANY(sqlc.arg(ip_pools)::text[]))
) r
GROUP BY 1, 2, 3, 4, 5, 6;

-- name: ReportPoolNames :many
SELECT id::text AS id, name FROM ip_pools;

-- name: ReportSourceNames :many
SELECT id::text AS id, name FROM api_keys WHERE id::text = ANY(sqlc.arg(ids)::text[]);

-- name: DeliveryReportPeaks :many
SELECT bucket, sum(sent)::bigint AS sent
FROM delivery_rollups
WHERE bucket >= sqlc.arg(range_from)::timestamptz AND bucket < sqlc.arg(range_to)::timestamptz
    AND (cardinality(sqlc.arg(mailboxes)::text[]) = 0 OR mailbox = ANY(sqlc.arg(mailboxes)::text[]))
    AND (cardinality(sqlc.arg(sending_domains)::text[]) = 0 OR sending_domain = ANY(sqlc.arg(sending_domains)::text[]))
    AND (cardinality(sqlc.arg(source_ids)::text[]) = 0 OR source_id = ANY(sqlc.arg(source_ids)::text[]))
    AND (cardinality(sqlc.arg(ip_pools)::text[]) = 0 OR ip_pool = ANY(sqlc.arg(ip_pools)::text[]))
GROUP BY bucket
ORDER BY bucket;

-- name: ReplyReport :many
SELECT date_bin(make_interval(secs => sqlc.arg(slot_seconds)::float8), r.t, sqlc.arg(range_from)::timestamptz)::timestamptz AS slot,
    (CASE WHEN sqlc.arg(by_provider)::boolean THEN mailbox ELSE '' END)::text AS mailbox,
    (CASE WHEN sqlc.arg(by_domain)::boolean THEN sending_domain ELSE '' END)::text AS sending_domain,
    (CASE WHEN sqlc.arg(by_code)::boolean THEN code ELSE 0 END)::integer AS code,
    (CASE WHEN sqlc.arg(by_enhanced)::boolean THEN enhanced ELSE '' END)::text AS enhanced,
    (CASE WHEN sqlc.arg(by_category)::boolean THEN category ELSE '' END)::text AS category,
    sum(attempts)::bigint AS attempts,
    sum(deferred_first)::bigint AS deferred_first
FROM (
    SELECT bucket AS t, mailbox, sending_domain, code, enhanced, category, attempts, deferred_first
    FROM reply_rollups
    WHERE bucket >= sqlc.arg(range_from)::timestamptz AND bucket < sqlc.arg(range_to)::timestamptz
        AND (cardinality(sqlc.arg(mailboxes)::text[]) = 0 OR mailbox = ANY(sqlc.arg(mailboxes)::text[]))
        AND (cardinality(sqlc.arg(sending_domains)::text[]) = 0 OR sending_domain = ANY(sqlc.arg(sending_domains)::text[]))
        AND (cardinality(sqlc.arg(codes)::integer[]) = 0 OR code = ANY(sqlc.arg(codes)::integer[]))
        AND (cardinality(sqlc.arg(enhanced_codes)::text[]) = 0 OR enhanced = ANY(sqlc.arg(enhanced_codes)::text[]))
        AND (cardinality(sqlc.arg(categories)::text[]) = 0 OR category = ANY(sqlc.arg(categories)::text[]))
    UNION ALL
    SELECT hour AS t, mailbox, sending_domain, code, enhanced, category, attempts, deferred_first
    FROM reply_rollups_hourly
    WHERE hour >= sqlc.arg(range_from)::timestamptz AND hour < sqlc.arg(range_to)::timestamptz
        AND (cardinality(sqlc.arg(mailboxes)::text[]) = 0 OR mailbox = ANY(sqlc.arg(mailboxes)::text[]))
        AND (cardinality(sqlc.arg(sending_domains)::text[]) = 0 OR sending_domain = ANY(sqlc.arg(sending_domains)::text[]))
        AND (cardinality(sqlc.arg(codes)::integer[]) = 0 OR code = ANY(sqlc.arg(codes)::integer[]))
        AND (cardinality(sqlc.arg(enhanced_codes)::text[]) = 0 OR enhanced = ANY(sqlc.arg(enhanced_codes)::text[]))
        AND (cardinality(sqlc.arg(categories)::text[]) = 0 OR category = ANY(sqlc.arg(categories)::text[]))
) r
GROUP BY 1, 2, 3, 4, 5, 6;

-- name: IPReport :many
SELECT date_bin(make_interval(secs => sqlc.arg(slot_seconds)::float8), r.hour, sqlc.arg(range_from)::timestamptz)::timestamptz AS slot,
    (CASE WHEN sqlc.arg(by_ip)::boolean THEN coalesce(i.public_address, '') ELSE '' END)::text AS ip,
    (CASE WHEN sqlc.arg(by_provider)::boolean THEN r.mailbox ELSE '' END)::text AS mailbox,
    (CASE WHEN sqlc.arg(by_pool)::boolean THEN p.name ELSE '' END)::text AS ip_pool,
    sum(r.delivered)::bigint AS delivered,
    sum(r.deferred)::bigint AS deferred,
    sum(r.returned)::bigint AS returned
FROM ip_rollups r
JOIN ips i ON i.id = r.ip_id
JOIN ip_pools p ON p.id = i.pool_id
WHERE r.hour >= sqlc.arg(range_from)::timestamptz AND r.hour < sqlc.arg(range_to)::timestamptz
    AND (cardinality(sqlc.arg(addresses)::text[]) = 0 OR i.public_address = ANY(sqlc.arg(addresses)::text[]))
    AND (cardinality(sqlc.arg(mailboxes)::text[]) = 0 OR r.mailbox = ANY(sqlc.arg(mailboxes)::text[]))
    AND (cardinality(sqlc.arg(ip_pools)::text[]) = 0 OR p.name = ANY(sqlc.arg(ip_pools)::text[]))
GROUP BY 1, 2, 3, 4;
