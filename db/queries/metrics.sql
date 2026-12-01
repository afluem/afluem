-- name: MetricGroups :many
WITH base AS (
    SELECT m.state,
        COALESCE(m.sent_at, m.first_event_at) AS created,
        CASE sqlc.arg(kind)::text
            WHEN 'provider' THEN COALESCE((sqlc.arg(mailbox_ids)::text[])[array_position(sqlc.arg(mailbox_domains)::text[], lower(split_part(m.recipient, '@', 2)))], 'other')
            WHEN 'sending_domain' THEN lower(CASE
                WHEN m.identity LIKE '%@%' THEN split_part(m.identity, '@', 2)
                WHEN m.identity IS NOT NULL THEN m.identity
                ELSE split_part(COALESCE(m.from_address, ''), '@', 2) END)
            ELSE '' END AS key,
        lower(CASE
            WHEN m.identity LIKE '%@%' THEN split_part(m.identity, '@', 2)
            WHEN m.identity IS NOT NULL THEN m.identity
            ELSE split_part(COALESCE(m.from_address, ''), '@', 2) END) AS sending_domain,
        o.attempts,
        r.category,
        (SELECT extract(epoch FROM min(e.occurred_at) - COALESCE(m.sent_at, m.first_event_at)) FROM delivery_events e
            WHERE e.connection_id = m.connection_id AND e.provider_message_id = m.provider_message_id
                AND e.recipient = m.recipient AND e.type = 'delivered')::float8 AS latency,
        (SELECT count(*) FROM delivery_events e
            WHERE e.connection_id = m.connection_id AND e.provider_message_id = m.provider_message_id
                AND e.recipient = m.recipient AND e.type = 'deferred') AS deferrals,
        (SELECT count(*) FROM suppression_records s WHERE s.message_id = m.id) AS suppressions
    FROM messages m
    LEFT JOIN outbox o ON o.id = m.outbox_id
    LEFT JOIN LATERAL (
        SELECT e.category FROM delivery_events e
        WHERE e.connection_id = m.connection_id AND e.provider_message_id = m.provider_message_id
            AND e.recipient = m.recipient AND e.reply_code IS NOT NULL
        ORDER BY e.occurred_at DESC, e.id DESC LIMIT 1
    ) r ON true
    WHERE COALESCE(m.sent_at, m.first_event_at) >= sqlc.arg(range_from)::timestamptz
        AND COALESCE(m.sent_at, m.first_event_at) < sqlc.arg(range_to)::timestamptz
        AND (NOT sqlc.arg(by_mailbox)::boolean
            OR lower(split_part(m.recipient, '@', 2)) = ANY(sqlc.arg(filter_domains)::text[])
            OR (sqlc.arg(other_mailbox)::boolean AND NOT lower(split_part(m.recipient, '@', 2)) = ANY(sqlc.arg(mailbox_domains)::text[])))
),
keyed AS (
    SELECT CASE WHEN sqlc.arg(collapse)::boolean THEN '' ELSE base.key END AS key,
        floor(extract(epoch FROM base.created - sqlc.arg(range_from)::timestamptz) / sqlc.arg(slot_seconds)::float8)::int AS slot,
        floor(extract(epoch FROM base.created) / 60)::bigint AS minute,
        base.state, base.sending_domain, base.attempts, base.category, base.latency, base.deferrals, base.suppressions
    FROM base
    WHERE (cardinality(sqlc.arg(sending_domains)::text[]) = 0 OR base.sending_domain = ANY(sqlc.arg(sending_domains)::text[]))
        AND NOT base.key = ANY(sqlc.arg(exclude_keys)::text[])
),
peaks AS (
    SELECT key, slot, max(n)::bigint AS peak FROM (
        SELECT key, slot, minute, count(*) AS n FROM keyed GROUP BY key, slot, minute
    ) per_minute GROUP BY key, slot
)
SELECT keyed.key::text AS key, keyed.slot,
    count(*) AS sent,
    count(*) FILTER (WHERE state = ANY(sqlc.arg(delivered_states)::text[])) AS delivered,
    count(*) FILTER (WHERE state = ANY(sqlc.arg(deferred_states)::text[])) AS deferred,
    count(*) FILTER (WHERE state = ANY(sqlc.arg(returned_states)::text[])) AS returned,
    count(*) FILTER (WHERE attempts IS NOT NULL) AS with_attempts,
    count(*) FILTER (WHERE state = ANY(sqlc.arg(delivered_states)::text[]) AND attempts IS NOT NULL) AS delivered_with_attempts,
    count(*) FILTER (WHERE state = ANY(sqlc.arg(delivered_states)::text[]) AND attempts <= 1) AS attempts_1,
    count(*) FILTER (WHERE state = ANY(sqlc.arg(delivered_states)::text[]) AND attempts = 2) AS attempts_2,
    count(*) FILTER (WHERE state = ANY(sqlc.arg(delivered_states)::text[]) AND attempts BETWEEN 3 AND 5) AS attempts_3_5,
    count(*) FILTER (WHERE state = ANY(sqlc.arg(delivered_states)::text[]) AND attempts >= 6) AS attempts_6_plus,
    COALESCE(sum(deferrals), 0)::bigint AS deferral_attempts,
    count(*) FILTER (WHERE state = ANY(sqlc.arg(returned_states)::text[]) AND category = ANY(sqlc.arg(recipient_causes)::text[])) AS returned_recipient,
    count(*) FILTER (WHERE state = ANY(sqlc.arg(returned_states)::text[]) AND category = ANY(sqlc.arg(policy_causes)::text[])) AS returned_policy,
    count(*) FILTER (WHERE state = ANY(sqlc.arg(returned_states)::text[]) AND category = 'expired') AS returned_expired,
    COALESCE(sum(suppressions), 0)::bigint AS suppressions_added,
    count(latency) FILTER (WHERE state = ANY(sqlc.arg(delivered_states)::text[])) AS with_latency,
    COALESCE(percentile_disc(0.5) WITHIN GROUP (ORDER BY latency) FILTER (WHERE state = ANY(sqlc.arg(delivered_states)::text[])), 0)::float8 AS latency_p50,
    COALESCE(percentile_disc(0.95) WITHIN GROUP (ORDER BY latency) FILTER (WHERE state = ANY(sqlc.arg(delivered_states)::text[])), 0)::float8 AS latency_p95,
    count(*) FILTER (WHERE state = ANY(sqlc.arg(delivered_states)::text[]) AND latency < 1) AS latency_under_1s,
    count(*) FILTER (WHERE state = ANY(sqlc.arg(delivered_states)::text[]) AND latency >= 1 AND latency < 5) AS latency_1s_5s,
    count(*) FILTER (WHERE state = ANY(sqlc.arg(delivered_states)::text[]) AND latency >= 5 AND latency < 30) AS latency_5s_30s,
    count(*) FILTER (WHERE state = ANY(sqlc.arg(delivered_states)::text[]) AND latency >= 30 AND latency < 300) AS latency_30s_5m,
    count(*) FILTER (WHERE state = ANY(sqlc.arg(delivered_states)::text[]) AND latency >= 300) AS latency_over_5m,
    count(DISTINCT sending_domain) FILTER (WHERE sending_domain <> '') AS sending_domains,
    max(peaks.peak)::bigint AS peak_per_minute
FROM keyed
JOIN peaks ON peaks.key = keyed.key AND peaks.slot = keyed.slot
GROUP BY keyed.key, keyed.slot
ORDER BY keyed.key, keyed.slot;
