-- +goose Up
CREATE TABLE suppression_records (
    tenant text NOT NULL,
    recipient text NOT NULL,
    topic text NOT NULL,
    reason text NOT NULL CHECK (reason IN ('hard_bounce', 'soft_bounce', 'complaint', 'unsubscribe', 'manual')),
    occurred_at timestamptz NOT NULL,
    expires_at timestamptz,
    revoked_at timestamptz,
    source text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    version bigint NOT NULL CHECK (version > 0),
    PRIMARY KEY (tenant, recipient, topic, reason)
);

CREATE INDEX suppression_records_lower_recipient ON suppression_records (lower(recipient));
CREATE INDEX suppression_records_created ON suppression_records (tenant, created_at DESC, recipient);

INSERT INTO suppression_records (tenant, recipient, topic, reason, occurred_at, revoked_at, source, created_at, updated_at, version)
SELECT
    'default',
    address,
    '*',
    CASE reason WHEN 'bounced' THEN 'hard_bounce' WHEN 'complained' THEN 'complaint' ELSE 'manual' END,
    date_trunc('milliseconds', created_at),
    date_trunc('milliseconds', lifted_at),
    evidence,
    date_trunc('milliseconds', created_at),
    date_trunc('milliseconds', COALESCE(lifted_at, created_at)),
    1
FROM suppressions
ON CONFLICT DO NOTHING;
