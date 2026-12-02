-- name: InsertDMARCReport :one
INSERT INTO dmarc_reports (domain_id, org_name, org_email, report_id, begin_at, end_at, policy, received_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (domain_id, org_name, report_id) DO NOTHING
RETURNING id;

-- name: InsertDMARCRecord :exec
INSERT INTO dmarc_records (report_id, source_ip, count, disposition, dkim, spf, header_from, envelope_from, dkim_domain, spf_domain)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10);

-- name: DMARCSources :many
SELECT d.id AS domain_id, d.name AS domain, host(x.source_ip)::text AS source_ip,
    EXISTS (SELECT 1 FROM ips WHERE ips.public_address = host(x.source_ip)) AS ours,
    sum(x.count)::bigint AS messages,
    COALESCE(sum(x.count) FILTER (WHERE x.dkim = 'pass' OR x.spf = 'pass'), 0)::bigint AS passed,
    COALESCE(sum(x.count) FILTER (WHERE x.dkim = 'pass'), 0)::bigint AS dkim_passed,
    COALESCE(sum(x.count) FILTER (WHERE x.spf = 'pass'), 0)::bigint AS spf_passed,
    COALESCE(sum(x.count) FILTER (WHERE x.disposition = 'quarantine'), 0)::bigint AS quarantined,
    COALESCE(sum(x.count) FILTER (WHERE x.disposition = 'reject'), 0)::bigint AS rejected,
    count(DISTINCT r.org_name)::bigint AS reporters,
    max(r.end_at)::timestamptz AS last_seen
FROM dmarc_records x
JOIN dmarc_reports r ON r.id = x.report_id
JOIN domains d ON d.id = r.domain_id
WHERE r.end_at > sqlc.arg(range_from)::timestamptz
    AND (sqlc.narg(domain_id)::uuid IS NULL OR r.domain_id = sqlc.narg(domain_id)::uuid)
GROUP BY d.id, d.name, x.source_ip
ORDER BY sum(x.count) DESC, d.name, x.source_ip
LIMIT sqlc.arg(max);

-- name: ListDMARCReports :many
SELECT r.id, d.id AS domain_id, d.name AS domain, r.org_name, r.org_email, r.report_id, r.begin_at, r.end_at, r.policy, r.received_at,
    COALESCE(sum(x.count), 0)::bigint AS messages,
    COALESCE(sum(x.count) FILTER (WHERE x.dkim = 'pass' OR x.spf = 'pass'), 0)::bigint AS passed
FROM dmarc_reports r
JOIN domains d ON d.id = r.domain_id
LEFT JOIN dmarc_records x ON x.report_id = r.id
WHERE r.end_at > sqlc.arg(range_from)::timestamptz
    AND (sqlc.narg(domain_id)::uuid IS NULL OR r.domain_id = sqlc.narg(domain_id)::uuid)
GROUP BY r.id, d.id, d.name
ORDER BY r.end_at DESC, r.org_name, r.id
LIMIT sqlc.arg(max);
