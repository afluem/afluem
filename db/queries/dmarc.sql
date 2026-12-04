-- name: InsertDMARCReport :one
INSERT INTO dmarc_reports (domain_id, org_name, org_email, report_id, begin_at, end_at, policy, received_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (domain_id, org_name, report_id) DO NOTHING
RETURNING id;

-- name: InsertDMARCRecord :exec
INSERT INTO dmarc_records (report_id, source_ip, count, disposition, dkim, spf, header_from, envelope_from, dkim_domain, spf_domain, dkim_result, spf_result,
    dkim_signatures, override_reasons, afluem_signed, receiver_forwarded, aligned_signature, google_default_key)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18);

-- name: DMARCSourceIPsDue :many
SELECT DISTINCT x.source_ip
FROM dmarc_records x
LEFT JOIN dmarc_source_names n ON n.source_ip = x.source_ip
WHERE n.source_ip IS NULL OR n.looked_up_at < sqlc.arg(stale_before)::timestamptz
LIMIT sqlc.arg(max);

-- name: UpsertDMARCSourceName :exec
INSERT INTO dmarc_source_names (source_ip, ptr, confirmed, looked_up_at, last_error)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (source_ip) DO UPDATE
SET ptr = CASE WHEN EXCLUDED.last_error IS NULL THEN EXCLUDED.ptr ELSE dmarc_source_names.ptr END,
    confirmed = CASE WHEN EXCLUDED.last_error IS NULL THEN EXCLUDED.confirmed ELSE dmarc_source_names.confirmed END,
    looked_up_at = EXCLUDED.looked_up_at, last_error = EXCLUDED.last_error;

-- name: GetDMARCSourceName :one
SELECT source_ip, ptr, confirmed, looked_up_at, last_error FROM dmarc_source_names WHERE source_ip = $1;

-- name: DMARCSourceEvidence :many
SELECT d.id AS domain_id, d.name AS domain, host(x.source_ip)::text AS source_ip,
    EXISTS (SELECT 1 FROM ips WHERE ips.public_address = host(x.source_ip)) AS ours,
    n.ptr, COALESCE(n.confirmed, false)::boolean AS ptr_confirmed,
    (x.dkim = 'pass' OR x.spf = 'pass')::boolean AS passed,
    x.afluem_signed, x.receiver_forwarded, x.aligned_signature, x.google_default_key,
    sum(x.count)::bigint AS messages,
    COALESCE(sum(x.count) FILTER (WHERE x.dkim = 'pass'), 0)::bigint AS dkim_passed,
    COALESCE(sum(x.count) FILTER (WHERE x.spf = 'pass'), 0)::bigint AS spf_passed,
    COALESCE(sum(x.count) FILTER (WHERE x.disposition = 'quarantine'), 0)::bigint AS quarantined,
    COALESCE(sum(x.count) FILTER (WHERE x.disposition = 'reject'), 0)::bigint AS rejected,
    array_agg(DISTINCT r.org_name)::text[] AS reporters,
    max(r.end_at)::timestamptz AS last_seen
FROM dmarc_records x
JOIN dmarc_reports r ON r.id = x.report_id
JOIN domains d ON d.id = r.domain_id
LEFT JOIN dmarc_source_names n ON n.source_ip = x.source_ip
WHERE r.end_at > sqlc.arg(range_from)::timestamptz
    AND (sqlc.narg(domain_id)::uuid IS NULL OR r.domain_id = sqlc.narg(domain_id)::uuid)
GROUP BY d.id, d.name, x.source_ip, n.ptr, n.confirmed, (x.dkim = 'pass' OR x.spf = 'pass'),
    x.afluem_signed, x.receiver_forwarded, x.aligned_signature, x.google_default_key;

-- name: DMARCDailyEvidence :many
SELECT ((r.end_at - interval '1 second') AT TIME ZONE 'UTC')::date AS day,
    host(x.source_ip)::text AS source_ip,
    EXISTS (SELECT 1 FROM ips WHERE ips.public_address = host(x.source_ip)) AS ours,
    n.ptr, COALESCE(n.confirmed, false)::boolean AS ptr_confirmed,
    (x.dkim = 'pass' OR x.spf = 'pass')::boolean AS passed,
    x.afluem_signed, x.receiver_forwarded,
    sum(x.count)::bigint AS messages
FROM dmarc_records x
JOIN dmarc_reports r ON r.id = x.report_id
LEFT JOIN dmarc_source_names n ON n.source_ip = x.source_ip
WHERE r.end_at > sqlc.arg(range_from)::timestamptz
    AND (sqlc.narg(domain_id)::uuid IS NULL OR r.domain_id = sqlc.narg(domain_id)::uuid)
GROUP BY 1, x.source_ip, n.ptr, n.confirmed, (x.dkim = 'pass' OR x.spf = 'pass'), x.afluem_signed, x.receiver_forwarded;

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
