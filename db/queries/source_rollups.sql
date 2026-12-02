-- name: AddSourceRollup :exec
INSERT INTO source_rollups AS r (bucket, source_type, source_id, shard, sent, delivered, deferred, returned)
VALUES ($1, $2, $3, pg_backend_pid() % 16, $4, $5, $6, $7)
ON CONFLICT (bucket, source_type, source_id, shard) DO UPDATE SET
    sent = r.sent + EXCLUDED.sent, delivered = r.delivered + EXCLUDED.delivered,
    deferred = r.deferred + EXCLUDED.deferred, returned = r.returned + EXCLUDED.returned;

-- name: SourceTotals :many
SELECT r.source_type, r.source_id, COALESCE(k.name, '')::text AS name,
    sum(r.sent)::bigint AS sent, sum(r.delivered)::bigint AS delivered,
    sum(r.deferred)::bigint AS deferred, sum(r.returned)::bigint AS returned
FROM source_rollups r
LEFT JOIN api_keys k ON r.source_type = 'api_key' AND k.id::text = r.source_id
WHERE r.bucket >= sqlc.arg(range_from)::timestamptz AND r.bucket < sqlc.arg(range_to)::timestamptz
GROUP BY r.source_type, r.source_id, k.name
ORDER BY sum(r.sent) DESC, sum(r.delivered) DESC, r.source_type, r.source_id
LIMIT sqlc.arg(max);
