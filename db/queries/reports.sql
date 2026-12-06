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
        AND ((cardinality(sqlc.arg(codes)::integer[]) = 0 AND cardinality(sqlc.arg(code_classes)::integer[]) = 0)
            OR code = ANY(sqlc.arg(codes)::integer[]) OR code / 100 = ANY(sqlc.arg(code_classes)::integer[]))
        AND (cardinality(sqlc.arg(enhanced_codes)::text[]) = 0 OR enhanced = ANY(sqlc.arg(enhanced_codes)::text[]))
        AND (cardinality(sqlc.arg(categories)::text[]) = 0 OR category = ANY(sqlc.arg(categories)::text[]))
    UNION ALL
    SELECT hour AS t, mailbox, sending_domain, code, enhanced, category, attempts, deferred_first
    FROM reply_rollups_hourly
    WHERE hour >= sqlc.arg(range_from)::timestamptz AND hour < sqlc.arg(range_to)::timestamptz
        AND (cardinality(sqlc.arg(mailboxes)::text[]) = 0 OR mailbox = ANY(sqlc.arg(mailboxes)::text[]))
        AND (cardinality(sqlc.arg(sending_domains)::text[]) = 0 OR sending_domain = ANY(sqlc.arg(sending_domains)::text[]))
        AND ((cardinality(sqlc.arg(codes)::integer[]) = 0 AND cardinality(sqlc.arg(code_classes)::integer[]) = 0)
            OR code = ANY(sqlc.arg(codes)::integer[]) OR code / 100 = ANY(sqlc.arg(code_classes)::integer[]))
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

-- name: DMARCReport :many
SELECT date_bin(make_interval(secs => sqlc.arg(slot_seconds)::float8), r.end_at - interval '1 second', sqlc.arg(range_from)::timestamptz)::timestamptz AS slot,
    (CASE WHEN sqlc.arg(by_domain)::boolean THEN d.name ELSE '' END)::text AS domain,
    (CASE WHEN sqlc.arg(by_reporter)::boolean THEN r.org_name ELSE '' END)::text AS reporter,
    (CASE WHEN sqlc.arg(by_source_ip)::boolean THEN host(x.source_ip) ELSE '' END)::text AS source_ip,
    (CASE WHEN sqlc.arg(by_disposition)::boolean THEN x.disposition ELSE '' END)::text AS disposition,
    (CASE WHEN sqlc.arg(by_dkim)::boolean THEN x.dkim ELSE '' END)::text AS dkim,
    (CASE WHEN sqlc.arg(by_spf)::boolean THEN x.spf ELSE '' END)::text AS spf,
    sum(x.count)::bigint AS messages,
    COALESCE(sum(x.count) FILTER (WHERE x.dkim = 'pass' OR x.spf = 'pass'), 0)::bigint AS passed,
    COALESCE(sum(x.count) FILTER (WHERE x.dkim = 'pass'), 0)::bigint AS dkim_passed,
    COALESCE(sum(x.count) FILTER (WHERE x.spf = 'pass'), 0)::bigint AS spf_passed,
    COALESCE(sum(x.count) FILTER (WHERE x.disposition = 'quarantine'), 0)::bigint AS quarantined,
    COALESCE(sum(x.count) FILTER (WHERE x.disposition = 'reject'), 0)::bigint AS rejected
FROM dmarc_records x
JOIN dmarc_reports r ON r.id = x.report_id
JOIN domains d ON d.id = r.domain_id
WHERE r.end_at > sqlc.arg(range_from)::timestamptz AND r.end_at <= sqlc.arg(range_to)::timestamptz
    AND (cardinality(sqlc.arg(domains)::text[]) = 0 OR d.name = ANY(sqlc.arg(domains)::text[]))
    AND (cardinality(sqlc.arg(reporters)::text[]) = 0 OR r.org_name = ANY(sqlc.arg(reporters)::text[]))
    AND (cardinality(sqlc.arg(source_ips)::text[]) = 0 OR host(x.source_ip) = ANY(sqlc.arg(source_ips)::text[]))
    AND (cardinality(sqlc.arg(dispositions)::text[]) = 0 OR x.disposition = ANY(sqlc.arg(dispositions)::text[]))
    AND (cardinality(sqlc.arg(dkim_results)::text[]) = 0 OR x.dkim = ANY(sqlc.arg(dkim_results)::text[]))
    AND (cardinality(sqlc.arg(spf_results)::text[]) = 0 OR x.spf = ANY(sqlc.arg(spf_results)::text[]))
GROUP BY 1, 2, 3, 4, 5, 6, 7;

-- name: TLSReport :many
SELECT date_bin(make_interval(secs => sqlc.arg(slot_seconds)::float8), r.end_at - interval '1 second', sqlc.arg(range_from)::timestamptz)::timestamptz AS slot,
    (CASE WHEN sqlc.arg(by_reporter)::boolean THEN r.org_name ELSE '' END)::text AS reporter,
    (CASE WHEN sqlc.arg(by_policy_domain)::boolean THEN p.policy_domain ELSE '' END)::text AS policy_domain,
    (CASE WHEN sqlc.arg(by_policy_type)::boolean THEN p.policy_type ELSE '' END)::text AS policy_type,
    sum(p.successful)::bigint AS successful,
    sum(p.failed)::bigint AS failed
FROM tlsrpt_received_policies p
JOIN tlsrpt_received r ON r.id = p.report_id
WHERE r.end_at > sqlc.arg(range_from)::timestamptz AND r.end_at <= sqlc.arg(range_to)::timestamptz
    AND (cardinality(sqlc.arg(reporters)::text[]) = 0 OR r.org_name = ANY(sqlc.arg(reporters)::text[]))
    AND (cardinality(sqlc.arg(policy_domains)::text[]) = 0 OR p.policy_domain = ANY(sqlc.arg(policy_domains)::text[]))
    AND (cardinality(sqlc.arg(policy_types)::text[]) = 0 OR p.policy_type = ANY(sqlc.arg(policy_types)::text[]))
GROUP BY 1, 2, 3, 4;

-- name: RequestReport :many
SELECT date_bin(make_interval(secs => sqlc.arg(slot_seconds)::float8), bucket, sqlc.arg(range_from)::timestamptz)::timestamptz AS slot,
    (CASE WHEN sqlc.arg(by_source)::boolean THEN source ELSE '' END)::text AS source,
    (CASE WHEN sqlc.arg(by_operation)::boolean THEN operation ELSE '' END)::text AS operation,
    (CASE WHEN sqlc.arg(by_status)::boolean THEN status ELSE 0 END)::integer AS status,
    (CASE WHEN sqlc.arg(by_actor)::boolean THEN actor_id ELSE '' END)::text AS actor_id,
    (CASE WHEN sqlc.arg(by_actor)::boolean THEN max(actor_name) ELSE '' END)::text AS actor_name,
    sum(requests)::bigint AS requests,
    coalesce(sum(requests) FILTER (WHERE status < 400), 0)::bigint AS succeeded,
    coalesce(sum(requests) FILTER (WHERE status >= 400 AND status < 500), 0)::bigint AS client_errors,
    coalesce(sum(requests) FILTER (WHERE status >= 500), 0)::bigint AS server_errors,
    sum(duration_ms)::bigint AS duration_ms
FROM request_rollups
WHERE bucket >= sqlc.arg(range_from)::timestamptz AND bucket < sqlc.arg(range_to)::timestamptz
    AND (cardinality(sqlc.arg(sources)::text[]) = 0 OR source = ANY(sqlc.arg(sources)::text[]))
    AND (cardinality(sqlc.arg(operations)::text[]) = 0 OR operation = ANY(sqlc.arg(operations)::text[]))
    AND ((cardinality(sqlc.arg(statuses)::int[]) = 0 AND cardinality(sqlc.arg(status_classes)::int[]) = 0)
        OR status = ANY(sqlc.arg(statuses)::int[]) OR status / 100 = ANY(sqlc.arg(status_classes)::int[]))
    AND (cardinality(sqlc.arg(actors)::text[]) = 0 OR actor_id = ANY(sqlc.arg(actors)::text[]))
GROUP BY 1, 2, 3, 4, 5;
