-- name: ListSavedReports :many
SELECT r.*, COALESCE(u.name, '')::text AS author_name
FROM saved_reports r
LEFT JOIN users u ON u.id = r.created_by
WHERE r.shared OR r.created_by = sqlc.arg(user_id)::uuid
ORDER BY lower(r.name), r.id;

-- name: GetSavedReport :one
SELECT r.*, COALESCE(u.name, '')::text AS author_name
FROM saved_reports r
LEFT JOIN users u ON u.id = r.created_by
WHERE r.id = $1;

-- name: CountSavedReports :one
SELECT count(*)::bigint FROM saved_reports;

-- name: InsertSavedReport :one
INSERT INTO saved_reports (name, description, definition, created_by, shared, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, sqlc.arg(at), sqlc.arg(at))
RETURNING id;

-- name: UpdateSavedReport :exec
UPDATE saved_reports SET name = $2, description = $3, definition = $4, shared = $5, updated_at = sqlc.arg(at)
WHERE id = $1;

-- name: DeleteSavedReport :exec
DELETE FROM saved_reports WHERE id = $1;
