-- name: FindSuppressionRecords :many
SELECT * FROM suppression_records
WHERE recipient = $1 AND tenant = ANY(sqlc.arg(tenants)::text[]);

-- name: GetSuppressionRecord :one
SELECT * FROM suppression_records
WHERE tenant = $1 AND recipient = $2 AND topic = $3 AND reason = $4;

-- name: InsertSuppressionRecord :execrows
INSERT INTO suppression_records (tenant, recipient, topic, reason, occurred_at, expires_at, revoked_at, source, created_at, updated_at, version)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, 1)
ON CONFLICT DO NOTHING;

-- name: UpdateSuppressionRecord :execrows
UPDATE suppression_records SET
    occurred_at = $5,
    expires_at = $6,
    revoked_at = $7,
    source = $8,
    created_at = $9,
    updated_at = $10,
    version = version + 1
WHERE tenant = $1 AND recipient = $2 AND topic = $3 AND reason = $4 AND version = sqlc.arg(version);

-- name: DeleteSuppressionRecords :execrows
DELETE FROM suppression_records WHERE tenant = $1 AND recipient = $2;

-- name: ListActiveSuppressionRecords :many
SELECT * FROM suppression_records
WHERE tenant = ANY(sqlc.arg(tenants)::text[])
    AND revoked_at IS NULL
    AND (expires_at IS NULL OR expires_at > now())
    AND strpos(lower(recipient), lower(sqlc.arg(q)::text)) > 0
    AND (cardinality(sqlc.arg(reasons)::text[]) = 0 OR reason = ANY(sqlc.arg(reasons)::text[]))
ORDER BY created_at DESC, recipient, topic, reason
LIMIT sqlc.arg(row_limit) OFFSET sqlc.arg(row_offset);

-- name: CountActiveSuppressionRecords :one
SELECT count(*) FROM suppression_records
WHERE tenant = ANY(sqlc.arg(tenants)::text[])
    AND revoked_at IS NULL
    AND (expires_at IS NULL OR expires_at > now())
    AND strpos(lower(recipient), lower(sqlc.arg(q)::text)) > 0
    AND (cardinality(sqlc.arg(reasons)::text[]) = 0 OR reason = ANY(sqlc.arg(reasons)::text[]));

-- name: CountActiveSuppressionRecordsByReason :many
SELECT reason, count(*) AS records FROM suppression_records
WHERE tenant = ANY(sqlc.arg(tenants)::text[])
    AND revoked_at IS NULL
    AND (expires_at IS NULL OR expires_at > now())
    AND strpos(lower(recipient), lower(sqlc.arg(q)::text)) > 0
GROUP BY reason;

-- name: SetSuppressionMessage :exec
UPDATE suppression_records SET message_id = sqlc.arg(message_id)
WHERE tenant = $1 AND recipient = $2 AND topic = $3 AND reason = $4;
