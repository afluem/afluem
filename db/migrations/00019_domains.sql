-- +goose Up
CREATE TABLE domains (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name text NOT NULL UNIQUE,
    dkim_selector text NOT NULL,
    dkim_public_key text NOT NULL,
    dkim_private_key bytea NOT NULL,
    checked_at timestamptz,
    last_check jsonb,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE domain_records (
    domain_id uuid NOT NULL REFERENCES domains (id) ON DELETE CASCADE,
    kind text NOT NULL CHECK (kind IN ('spf', 'dkim', 'dmarc', 'return_path')),
    state text NOT NULL CHECK (state IN ('verified', 'missing', 'mismatch')),
    found text,
    PRIMARY KEY (domain_id, kind)
);

CREATE INDEX domains_due ON domains (checked_at NULLS FIRST);
