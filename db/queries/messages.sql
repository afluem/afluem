-- name: ListMessageRows :many
WITH matched AS (
    SELECT m.*, COALESCE(m.sent_at, m.first_event_at)::timestamptz AS created_at
    FROM messages m
    WHERE COALESCE(m.sent_at, m.first_event_at) >= sqlc.arg(range_from)::timestamptz
        AND COALESCE(m.sent_at, m.first_event_at) < sqlc.arg(range_to)::timestamptz
        AND (cardinality(sqlc.arg(states)::text[]) = 0 OR m.state = ANY(sqlc.arg(states)::text[]))
        AND (NOT sqlc.arg(by_mailbox)::boolean
            OR split_part(m.recipient, '@', 2) = ANY(sqlc.arg(mailbox_domains)::text[])
            OR (sqlc.arg(other_mailbox)::boolean AND NOT split_part(m.recipient, '@', 2) = ANY(sqlc.arg(known_domains)::text[])))
        AND (cardinality(sqlc.arg(sending_domains)::text[]) = 0
            OR lower(CASE
                WHEN m.identity LIKE '%@%' THEN split_part(m.identity, '@', 2)
                WHEN m.identity IS NOT NULL THEN m.identity
                ELSE split_part(COALESCE(m.from_address, ''), '@', 2) END) = ANY(sqlc.arg(sending_domains)::text[]))
        AND NOT EXISTS (
            SELECT 1 FROM unnest(sqlc.arg(terms)::text[]) AS t(term)
            WHERE strpos(lower(m.recipient || ' ' || COALESCE(m.subject, '') || ' ' || m.id::text || ' ' || m.provider_message_id || ' ' || COALESCE(m.header_message_id, '')), t.term) = 0
        )
)
SELECT matched.id, matched.connection_id, matched.provider_message_id, matched.recipient, matched.state, matched.external,
    matched.last_event_at, matched.from_address, matched.subject, matched.region, matched.identity, matched.configuration_set,
    matched.created_at, c.provider AS connection_provider, o.attempts AS outbox_attempts,
    r.reply_code, r.reply_enhanced, r.category,
    count(*) OVER () AS total
FROM matched
JOIN provider_connections c ON c.id = matched.connection_id
LEFT JOIN outbox o ON o.id = matched.outbox_id
LEFT JOIN LATERAL (
    SELECT e.reply_code, e.reply_enhanced, e.category FROM delivery_events e
    WHERE e.connection_id = matched.connection_id AND e.provider_message_id = matched.provider_message_id
        AND e.recipient = matched.recipient AND e.reply_code IS NOT NULL
    ORDER BY e.occurred_at DESC, e.id DESC LIMIT 1
) r ON true
ORDER BY
    CASE WHEN sqlc.arg(oldest_first)::boolean THEN matched.created_at END ASC,
    CASE WHEN NOT sqlc.arg(oldest_first)::boolean THEN matched.created_at END DESC,
    CASE WHEN sqlc.arg(oldest_first)::boolean THEN matched.id END ASC,
    CASE WHEN NOT sqlc.arg(oldest_first)::boolean THEN matched.id END DESC
LIMIT sqlc.arg(row_limit) OFFSET sqlc.arg(row_offset);

-- name: GetMessageRow :one
SELECT m.*, COALESCE(m.sent_at, m.first_event_at)::timestamptz AS created_at, c.provider AS connection_provider,
    o.attempts AS outbox_attempts, r.reply_code, r.reply_enhanced, r.category
FROM messages m
JOIN provider_connections c ON c.id = m.connection_id
LEFT JOIN outbox o ON o.id = m.outbox_id
LEFT JOIN LATERAL (
    SELECT e.reply_code, e.reply_enhanced, e.category FROM delivery_events e
    WHERE e.connection_id = m.connection_id AND e.provider_message_id = m.provider_message_id
        AND e.recipient = m.recipient AND e.reply_code IS NOT NULL
    ORDER BY e.occurred_at DESC, e.id DESC LIMIT 1
) r ON true
WHERE m.id = $1;

-- name: GetMessageNeighbors :one
WITH matched AS (
    SELECT m.id, COALESCE(m.sent_at, m.first_event_at) AS created_at
    FROM messages m
    WHERE COALESCE(m.sent_at, m.first_event_at) >= sqlc.arg(range_from)::timestamptz
        AND COALESCE(m.sent_at, m.first_event_at) < sqlc.arg(range_to)::timestamptz
        AND (cardinality(sqlc.arg(states)::text[]) = 0 OR m.state = ANY(sqlc.arg(states)::text[]))
        AND (NOT sqlc.arg(by_mailbox)::boolean
            OR split_part(m.recipient, '@', 2) = ANY(sqlc.arg(mailbox_domains)::text[])
            OR (sqlc.arg(other_mailbox)::boolean AND NOT split_part(m.recipient, '@', 2) = ANY(sqlc.arg(known_domains)::text[])))
        AND (cardinality(sqlc.arg(sending_domains)::text[]) = 0
            OR lower(CASE
                WHEN m.identity LIKE '%@%' THEN split_part(m.identity, '@', 2)
                WHEN m.identity IS NOT NULL THEN m.identity
                ELSE split_part(COALESCE(m.from_address, ''), '@', 2) END) = ANY(sqlc.arg(sending_domains)::text[]))
        AND NOT EXISTS (
            SELECT 1 FROM unnest(sqlc.arg(terms)::text[]) AS t(term)
            WHERE strpos(lower(m.recipient || ' ' || COALESCE(m.subject, '') || ' ' || m.id::text || ' ' || m.provider_message_id || ' ' || COALESCE(m.header_message_id, '')), t.term) = 0
        )
),
ranked AS (
    SELECT matched.id AS message_id,
        row_number() OVER (ORDER BY
            CASE WHEN sqlc.arg(oldest_first)::boolean THEN created_at END ASC,
            CASE WHEN NOT sqlc.arg(oldest_first)::boolean THEN created_at END DESC,
            CASE WHEN sqlc.arg(oldest_first)::boolean THEN matched.id END ASC,
            CASE WHEN NOT sqlc.arg(oldest_first)::boolean THEN matched.id END DESC) AS position,
        lag(matched.id) OVER (ORDER BY
            CASE WHEN sqlc.arg(oldest_first)::boolean THEN created_at END ASC,
            CASE WHEN NOT sqlc.arg(oldest_first)::boolean THEN created_at END DESC,
            CASE WHEN sqlc.arg(oldest_first)::boolean THEN matched.id END ASC,
            CASE WHEN NOT sqlc.arg(oldest_first)::boolean THEN matched.id END DESC) AS previous_id,
        lead(matched.id) OVER (ORDER BY
            CASE WHEN sqlc.arg(oldest_first)::boolean THEN created_at END ASC,
            CASE WHEN NOT sqlc.arg(oldest_first)::boolean THEN created_at END DESC,
            CASE WHEN sqlc.arg(oldest_first)::boolean THEN matched.id END ASC,
            CASE WHEN NOT sqlc.arg(oldest_first)::boolean THEN matched.id END DESC) AS next_id,
        count(*) OVER () AS total
    FROM matched
)
SELECT position, previous_id::uuid AS previous_id, next_id::uuid AS next_id, total FROM ranked WHERE message_id = sqlc.arg(id)::uuid;
