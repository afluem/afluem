-- name: DeleteOldIPSends :execrows
DELETE FROM ip_sends s
USING (SELECT o.ip_id, o.hour, o.shard FROM ip_sends o WHERE o.hour < sqlc.arg(before)::timestamptz LIMIT sqlc.arg(max)) old
WHERE s.ip_id = old.ip_id AND s.hour = old.hour AND s.shard = old.shard;

-- name: DeleteOldDMARCReports :execrows
DELETE FROM dmarc_reports WHERE id IN (
    SELECT r.id FROM dmarc_reports r WHERE r.end_at < sqlc.arg(before)::timestamptz LIMIT sqlc.arg(max)
);

-- name: DeleteUnusedMTABodies :execrows
DELETE FROM mta_bodies WHERE id IN (
    SELECT b.id FROM mta_bodies b
    WHERE b.created_at < sqlc.arg(before)::timestamptz
        AND NOT EXISTS (SELECT 1 FROM mta_queue q WHERE q.body_id = b.id)
    LIMIT sqlc.arg(max)
);

-- name: DeleteOldSourceHours :execrows
DELETE FROM source_hours s
USING (SELECT o.source_type, o.source_id, o.hour FROM source_hours o WHERE o.hour < sqlc.arg(before)::timestamptz LIMIT sqlc.arg(max)) old
WHERE s.source_type = old.source_type AND s.source_id = old.source_id AND s.hour = old.hour;

-- name: DeleteOldIdempotencyKeys :execrows
DELETE FROM idempotency_keys WHERE (api_key_id, key) IN (
    SELECT i.api_key_id, i.key FROM idempotency_keys i WHERE i.created_at <= sqlc.arg(before)::timestamptz LIMIT sqlc.arg(max)
);

-- name: DeleteExpiredSessions :execrows
DELETE FROM sessions WHERE token_hash IN (
    SELECT x.token_hash FROM sessions x WHERE x.expires_at <= sqlc.arg(at)::timestamptz OR x.last_seen_at <= sqlc.arg(idle_before)::timestamptz LIMIT sqlc.arg(max)
);

-- name: DeleteExpiredSignupCodes :execrows
DELETE FROM signup_codes WHERE email IN (
    SELECT x.email FROM signup_codes x WHERE x.expires_at <= sqlc.arg(at)::timestamptz LIMIT sqlc.arg(max)
);

-- name: DeleteExpiredOAuthCodes :execrows
DELETE FROM oauth_codes WHERE code_hash IN (
    SELECT x.code_hash FROM oauth_codes x WHERE x.expires_at <= sqlc.arg(at)::timestamptz LIMIT sqlc.arg(max)
);

-- name: DeleteExpiredOAuthTokens :execrows
DELETE FROM oauth_tokens WHERE token_hash IN (
    SELECT t.token_hash FROM oauth_tokens t WHERE t.expires_at <= sqlc.arg(at)::timestamptz LIMIT sqlc.arg(max)
);

-- name: DeleteStaleOAuthClients :execrows
DELETE FROM oauth_clients WHERE id IN (
    SELECT c.id FROM oauth_clients c
    WHERE c.created_at < sqlc.arg(before)::timestamptz
        AND NOT EXISTS (SELECT 1 FROM oauth_grants g WHERE g.client_id = c.id)
        AND NOT EXISTS (SELECT 1 FROM oauth_codes o WHERE o.client_id = c.id)
    LIMIT sqlc.arg(max)
);

-- name: DeleteOldTLSReports :execrows
DELETE FROM tlsrpt_reports r
USING (SELECT o.day, o.domain FROM tlsrpt_reports o WHERE o.day < sqlc.arg(before)::date LIMIT sqlc.arg(max)) old
WHERE r.day = old.day AND r.domain = old.domain;

-- name: DeleteForgottenMTANodes :execrows
DELETE FROM mta_nodes WHERE id IN (
    SELECT n.id FROM mta_nodes n WHERE n.seen_at < now() - make_interval(secs => sqlc.arg(forget_seconds)::float8) LIMIT sqlc.arg(max)
);
