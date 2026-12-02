-- name: AddTLSResult :exec
INSERT INTO tlsrpt_results (day, domain, policy_type, policy_id, result, sending_ip, mx_host, sessions)
VALUES ($1, $2, $3, $4, $5, $6, $7, 1)
ON CONFLICT (day, domain, policy_type, policy_id, result, sending_ip, mx_host)
DO UPDATE SET sessions = tlsrpt_results.sessions + 1;
