-- name: ListMessagesNewest :many
SELECT m.*, k.name AS source_name, ipp.name AS ip_pool_name, e.opens, e.clicks
FROM messages_matching(sqlc.arg(range_from)::timestamptz, sqlc.arg(range_to)::timestamptz, sqlc.arg(states)::text[], sqlc.arg(mailboxes)::text[], sqlc.arg(sending_domains)::text[], sqlc.arg(term)::text, sqlc.arg(term_prefix)::text, sqlc.narg(term_id)::uuid, sqlc.arg(sources)::text[], sqlc.arg(pools)::text[], sqlc.arg(engaged)::text[]) m
LEFT JOIN api_keys k ON m.source_type = 'api_key' AND k.id::text = m.source_id
LEFT JOIN ip_pools ipp ON ipp.id = m.ip_pool_id
LEFT JOIN message_engagement e ON e.message_id = m.id
ORDER BY m.created_at DESC, m.id DESC
LIMIT sqlc.arg(row_limit) OFFSET sqlc.arg(row_offset);

-- name: ListMessagesOldest :many
SELECT m.*, k.name AS source_name, ipp.name AS ip_pool_name, e.opens, e.clicks
FROM messages_matching(sqlc.arg(range_from)::timestamptz, sqlc.arg(range_to)::timestamptz, sqlc.arg(states)::text[], sqlc.arg(mailboxes)::text[], sqlc.arg(sending_domains)::text[], sqlc.arg(term)::text, sqlc.arg(term_prefix)::text, sqlc.narg(term_id)::uuid, sqlc.arg(sources)::text[], sqlc.arg(pools)::text[], sqlc.arg(engaged)::text[]) m
LEFT JOIN api_keys k ON m.source_type = 'api_key' AND k.id::text = m.source_id
LEFT JOIN ip_pools ipp ON ipp.id = m.ip_pool_id
LEFT JOIN message_engagement e ON e.message_id = m.id
ORDER BY m.created_at, m.id
LIMIT sqlc.arg(row_limit) OFFSET sqlc.arg(row_offset);

-- name: CountMessages :one
SELECT count(*) FROM (
    SELECT 1 FROM messages_matching(sqlc.arg(range_from)::timestamptz, sqlc.arg(range_to)::timestamptz, sqlc.arg(states)::text[], sqlc.arg(mailboxes)::text[], sqlc.arg(sending_domains)::text[], sqlc.arg(term)::text, sqlc.arg(term_prefix)::text, sqlc.narg(term_id)::uuid, sqlc.arg(sources)::text[], sqlc.arg(pools)::text[], sqlc.arg(engaged)::text[])
    LIMIT sqlc.arg(cap)
) capped;

-- name: CountMessagesNewer :one
SELECT count(*) FROM (
    SELECT 1 FROM messages_matching(sqlc.arg(range_from)::timestamptz, sqlc.arg(range_to)::timestamptz, sqlc.arg(states)::text[], sqlc.arg(mailboxes)::text[], sqlc.arg(sending_domains)::text[], sqlc.arg(term)::text, sqlc.arg(term_prefix)::text, sqlc.narg(term_id)::uuid, sqlc.arg(sources)::text[], sqlc.arg(pools)::text[], sqlc.arg(engaged)::text[]) m
    WHERE (m.created_at, m.id) > (sqlc.arg(created_at)::timestamptz, sqlc.arg(id)::uuid)
    LIMIT sqlc.arg(cap)
) capped;

-- name: CountMessagesOlder :one
SELECT count(*) FROM (
    SELECT 1 FROM messages_matching(sqlc.arg(range_from)::timestamptz, sqlc.arg(range_to)::timestamptz, sqlc.arg(states)::text[], sqlc.arg(mailboxes)::text[], sqlc.arg(sending_domains)::text[], sqlc.arg(term)::text, sqlc.arg(term_prefix)::text, sqlc.narg(term_id)::uuid, sqlc.arg(sources)::text[], sqlc.arg(pools)::text[], sqlc.arg(engaged)::text[]) m
    WHERE (m.created_at, m.id) < (sqlc.arg(created_at)::timestamptz, sqlc.arg(id)::uuid)
    LIMIT sqlc.arg(cap)
) capped;

-- name: NextNewerMessage :one
SELECT m.id FROM messages_matching(sqlc.arg(range_from)::timestamptz, sqlc.arg(range_to)::timestamptz, sqlc.arg(states)::text[], sqlc.arg(mailboxes)::text[], sqlc.arg(sending_domains)::text[], sqlc.arg(term)::text, sqlc.arg(term_prefix)::text, sqlc.narg(term_id)::uuid, sqlc.arg(sources)::text[], sqlc.arg(pools)::text[], sqlc.arg(engaged)::text[]) m
WHERE (m.created_at, m.id) > (sqlc.arg(created_at)::timestamptz, sqlc.arg(id)::uuid)
ORDER BY m.created_at, m.id
LIMIT 1;

-- name: NextOlderMessage :one
SELECT m.id FROM messages_matching(sqlc.arg(range_from)::timestamptz, sqlc.arg(range_to)::timestamptz, sqlc.arg(states)::text[], sqlc.arg(mailboxes)::text[], sqlc.arg(sending_domains)::text[], sqlc.arg(term)::text, sqlc.arg(term_prefix)::text, sqlc.narg(term_id)::uuid, sqlc.arg(sources)::text[], sqlc.arg(pools)::text[], sqlc.arg(engaged)::text[]) m
WHERE (m.created_at, m.id) < (sqlc.arg(created_at)::timestamptz, sqlc.arg(id)::uuid)
ORDER BY m.created_at DESC, m.id DESC
LIMIT 1;

-- name: GetMessageRow :one
SELECT m.*, k.name AS source_name, ipp.name AS ip_pool_name
FROM messages m
LEFT JOIN api_keys k ON m.source_type = 'api_key' AND k.id::text = m.source_id
LEFT JOIN ip_pools ipp ON ipp.id = m.ip_pool_id
WHERE m.id = $1;

-- name: MessageMatches :one
SELECT EXISTS (
    SELECT 1 FROM messages_matching(sqlc.arg(range_from)::timestamptz, sqlc.arg(range_to)::timestamptz, sqlc.arg(states)::text[], sqlc.arg(mailboxes)::text[], sqlc.arg(sending_domains)::text[], sqlc.arg(term)::text, sqlc.arg(term_prefix)::text, sqlc.narg(term_id)::uuid, sqlc.arg(sources)::text[], sqlc.arg(pools)::text[], sqlc.arg(engaged)::text[]) m
    WHERE m.id = sqlc.arg(id)::uuid
);
