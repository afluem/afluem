-- +goose Up
CREATE TABLE tlsrpt_received (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    org_name text NOT NULL,
    contact text NOT NULL,
    report_id text NOT NULL,
    begin_at timestamptz NOT NULL,
    end_at timestamptz NOT NULL,
    received_at timestamptz NOT NULL,
    UNIQUE (org_name, report_id)
);

CREATE INDEX tlsrpt_received_end ON tlsrpt_received (end_at);

CREATE TABLE tlsrpt_received_policies (
    report_id uuid NOT NULL REFERENCES tlsrpt_received (id) ON DELETE CASCADE,
    policy_type text NOT NULL,
    policy_domain text NOT NULL,
    successful bigint NOT NULL CHECK (successful >= 0),
    failed bigint NOT NULL CHECK (failed >= 0),
    failures jsonb NOT NULL DEFAULT '[]'
);

CREATE INDEX tlsrpt_received_policies_report ON tlsrpt_received_policies (report_id);
