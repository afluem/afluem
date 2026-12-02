-- name: AddTLSResult :exec
INSERT INTO tlsrpt_results (day, domain, policy_type, policy_id, result, sending_ip, mx_host, sessions)
VALUES ($1, $2, $3, $4, $5, $6, $7, 1)
ON CONFLICT (day, domain, policy_type, policy_id, result, sending_ip, mx_host)
DO UPDATE SET sessions = tlsrpt_results.sessions + 1;

-- name: ClaimTLSReports :many
INSERT INTO tlsrpt_reports (day, domain, status, claimed_at)
SELECT r.day, r.domain, 'sending', sqlc.arg(now)::timestamptz
FROM (SELECT DISTINCT day, domain FROM tlsrpt_results WHERE day < sqlc.arg(today)::date) r
WHERE NOT EXISTS (SELECT 1 FROM tlsrpt_reports p WHERE p.day = r.day AND p.domain = r.domain)
ORDER BY r.day, r.domain
LIMIT sqlc.arg(batch)::integer
ON CONFLICT DO NOTHING
RETURNING day, domain;

-- name: ListTLSResults :many
SELECT policy_type, policy_id, result, sending_ip, mx_host, sessions FROM tlsrpt_results
WHERE day = $1 AND domain = $2
ORDER BY policy_type, policy_id, result, sending_ip, mx_host;

-- name: GetMTASTSPolicyByID :one
SELECT * FROM mta_sts_policies WHERE domain = $1 AND policy_id = $2;

-- name: FinishTLSReport :exec
UPDATE tlsrpt_reports SET status = $3, detail = $4, finished_at = sqlc.arg(at)::timestamptz WHERE day = $1 AND domain = $2;

-- name: DeleteTLSResults :exec
DELETE FROM tlsrpt_results WHERE day = $1 AND domain = $2;

-- name: PruneTLSReports :exec
DELETE FROM tlsrpt_reports WHERE day < sqlc.arg(before)::date;
