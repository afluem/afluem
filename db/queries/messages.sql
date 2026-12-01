-- name: ListMessages :many
SELECT m.*, c.provider AS connection_provider, o.attempts AS outbox_attempts
FROM messages_matching(sqlc.arg(range_from)::timestamptz, sqlc.arg(range_to)::timestamptz, sqlc.arg(states)::text[], sqlc.arg(mailboxes)::text[], sqlc.arg(sending_domains)::text[], sqlc.arg(patterns)::text[]) m
JOIN provider_connections c ON c.id = m.connection_id
LEFT JOIN outbox o ON o.id = m.outbox_id
ORDER BY m.created_at DESC, m.id DESC
LIMIT sqlc.arg(row_limit) OFFSET sqlc.arg(row_offset);

-- name: CountMessages :one
SELECT count(*) FROM messages_matching(sqlc.arg(range_from)::timestamptz, sqlc.arg(range_to)::timestamptz, sqlc.arg(states)::text[], sqlc.arg(mailboxes)::text[], sqlc.arg(sending_domains)::text[], sqlc.arg(patterns)::text[]);

-- name: MessageNeighbors :one
SELECT position, previous_id::uuid AS previous_id, next_id::uuid AS next_id FROM (
    SELECT id,
        row_number() OVER w AS position,
        lag(id) OVER w AS previous_id,
        lead(id) OVER w AS next_id
    FROM messages_matching(sqlc.arg(range_from)::timestamptz, sqlc.arg(range_to)::timestamptz, sqlc.arg(states)::text[], sqlc.arg(mailboxes)::text[], sqlc.arg(sending_domains)::text[], sqlc.arg(patterns)::text[])
    WINDOW w AS (ORDER BY created_at DESC, id DESC)
) ranked
WHERE id = sqlc.arg(id)::uuid;

-- name: GetMessageRow :one
SELECT m.*, c.provider AS connection_provider, o.attempts AS outbox_attempts
FROM messages m
JOIN provider_connections c ON c.id = m.connection_id
LEFT JOIN outbox o ON o.id = m.outbox_id
WHERE m.id = $1;
