-- name: GetInstance :one
SELECT id, created_at FROM instance;

-- name: DatabaseSize :one
SELECT current_database()::text AS name, pg_database_size(current_database())::bigint AS size_bytes;
