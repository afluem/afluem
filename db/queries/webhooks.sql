-- name: InsertWebhook :one
INSERT INTO webhooks (id, url, events, secret, secret_hint, format, created_at)
VALUES ($1, $2, $3, $4, $5, $6, sqlc.arg(at))
RETURNING *;

-- name: ListWebhooks :many
SELECT * FROM webhooks ORDER BY created_at, id;

-- name: GetWebhook :one
SELECT * FROM webhooks WHERE id = $1;

-- name: DisableWebhook :one
UPDATE webhooks SET
    disabled_at = COALESCE(disabled_at, sqlc.arg(at)),
    disabled_reason = COALESCE(disabled_reason, sqlc.arg(reason))
WHERE id = $1
RETURNING *;

-- name: EnableWebhook :one
UPDATE webhooks SET disabled_at = NULL, disabled_reason = NULL WHERE id = $1 RETURNING *;

-- name: DeleteWebhook :execrows
DELETE FROM webhooks WHERE id = $1;

-- name: CountWebhooks :one
SELECT count(*) FROM webhooks;
