-- name: GetMTASTSPolicy :one
SELECT * FROM mta_sts_policies WHERE domain = $1 AND expires_at > sqlc.arg(now)::timestamptz;

-- name: PutMTASTSPolicy :exec
INSERT INTO mta_sts_policies (domain, policy_id, mode, mx, max_age_seconds, fetched_at, expires_at)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (domain) DO UPDATE SET policy_id = EXCLUDED.policy_id, mode = EXCLUDED.mode, mx = EXCLUDED.mx,
    max_age_seconds = EXCLUDED.max_age_seconds, fetched_at = EXCLUDED.fetched_at, expires_at = EXCLUDED.expires_at;
