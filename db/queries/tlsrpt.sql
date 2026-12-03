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
RETURNING day, domain, attempts;

-- name: ReclaimTLSReports :many
UPDATE tlsrpt_reports SET status = 'sending', claimed_at = sqlc.arg(now)::timestamptz, attempts = attempts + 1, next_attempt_at = NULL
WHERE (day, domain) IN (
    SELECT p.day, p.domain FROM tlsrpt_reports p
    WHERE (p.status = 'retry' AND p.next_attempt_at <= sqlc.arg(now)::timestamptz)
        OR (p.status = 'sending' AND p.claimed_at < sqlc.arg(stale_before)::timestamptz)
    ORDER BY p.day, p.domain
    LIMIT sqlc.arg(batch)::integer
    FOR UPDATE SKIP LOCKED
)
RETURNING day, domain, attempts;

-- name: RetryTLSReport :exec
UPDATE tlsrpt_reports SET status = 'retry', detail = $3, next_attempt_at = sqlc.arg(next)::timestamptz WHERE day = $1 AND domain = $2;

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

-- name: InsertReceivedTLSReport :one
INSERT INTO tlsrpt_received (org_name, contact, report_id, begin_at, end_at, received_at)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (org_name, report_id) DO NOTHING
RETURNING id;

-- name: InsertReceivedTLSPolicy :exec
INSERT INTO tlsrpt_received_policies (report_id, policy_type, policy_domain, successful, failed, failures)
VALUES ($1, $2, $3, $4, $5, $6);

-- name: ListReceivedTLSReports :many
SELECT * FROM tlsrpt_received
WHERE end_at > sqlc.arg(range_from)::timestamptz
ORDER BY end_at DESC, org_name, id
LIMIT sqlc.arg(max);

-- name: ListReceivedTLSPolicies :many
SELECT * FROM tlsrpt_received_policies
WHERE report_id = ANY(sqlc.arg(ids)::uuid[])
ORDER BY report_id, policy_domain, policy_type;
