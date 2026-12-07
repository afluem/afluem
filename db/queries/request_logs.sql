-- name: InsertRequestLogs :copyfrom
INSERT INTO request_logs (
    id, at, source, method, path, operation, status, duration_ms,
    actor_type, actor_id, actor_name, on_behalf_of, ip, user_agent, query, message_ids,
    request_headers, request_body, request_truncated, response_headers, response_body, response_truncated, grant_id
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8,
    $9, $10, $11, $12, $13, $14, $15, $16,
    $17, $18, $19, $20, $21, $22, $23
);

-- name: ListRequestLogs :many
SELECT id, at, source, method, path, operation, status, duration_ms,
    actor_type, actor_id, actor_name, on_behalf_of, ip, user_agent, message_ids
FROM request_logs
WHERE at >= sqlc.arg(range_from)::timestamptz AND at < sqlc.arg(range_to)::timestamptz
    AND (cardinality(sqlc.arg(sources)::text[]) = 0 OR source = ANY (sqlc.arg(sources)::text[]))
    AND (cardinality(sqlc.arg(classes)::int[]) = 0 OR status / 100 = ANY (sqlc.arg(classes)::int[]))
    AND (sqlc.arg(actor)::text = '' OR actor_id = sqlc.arg(actor)::text)
    AND NOT EXISTS (
        SELECT 1 FROM unnest(sqlc.arg(words)::text[]) AS w
        WHERE strpos(lower(id || ' ' || path || ' ' || operation || ' ' || actor_name || ' ' || on_behalf_of), w) = 0
    )
    AND (sqlc.narg(after_at)::timestamptz IS NULL OR (at, id) < (sqlc.narg(after_at)::timestamptz, sqlc.arg(after_id)::text))
ORDER BY at DESC, id DESC
LIMIT sqlc.arg(row_limit);

-- name: CountRequestLogs :one
SELECT count(*) FROM (
    SELECT 1 FROM request_logs
    WHERE at >= sqlc.arg(range_from)::timestamptz AND at < sqlc.arg(range_to)::timestamptz
        AND (cardinality(sqlc.arg(sources)::text[]) = 0 OR source = ANY (sqlc.arg(sources)::text[]))
        AND (cardinality(sqlc.arg(classes)::int[]) = 0 OR status / 100 = ANY (sqlc.arg(classes)::int[]))
        AND (sqlc.arg(actor)::text = '' OR actor_id = sqlc.arg(actor)::text)
        AND NOT EXISTS (
            SELECT 1 FROM unnest(sqlc.arg(words)::text[]) AS w
            WHERE strpos(lower(id || ' ' || path || ' ' || operation || ' ' || actor_name || ' ' || on_behalf_of), w) = 0
        )
    LIMIT sqlc.arg(row_limit)
) AS matched;

-- name: GetRequestLog :one
SELECT * FROM request_logs
WHERE at >= sqlc.arg(at)::timestamptz AND at < sqlc.arg(at)::timestamptz + interval '1 millisecond' AND id = sqlc.arg(id);

-- name: AddRequestRollups :exec
INSERT INTO request_rollups (bucket, source, operation, status, actor_type, actor_id, actor_name, requests, duration_ms)
SELECT unnest(sqlc.arg(buckets)::timestamptz[]), unnest(sqlc.arg(sources)::text[]), unnest(sqlc.arg(operations)::text[]),
    unnest(sqlc.arg(statuses)::int[]), unnest(sqlc.arg(actor_types)::text[]), unnest(sqlc.arg(actor_ids)::text[]),
    unnest(sqlc.arg(actor_names)::text[]), unnest(sqlc.arg(request_counts)::bigint[]), unnest(sqlc.arg(durations)::bigint[])
ON CONFLICT (bucket, source, operation, status, actor_type, actor_id) DO UPDATE
SET requests = request_rollups.requests + excluded.requests,
    duration_ms = request_rollups.duration_ms + excluded.duration_ms,
    actor_name = excluded.actor_name;
