-- +goose Up
ALTER TABLE domain_records DROP CONSTRAINT domain_records_kind_check;
ALTER TABLE domain_records ADD CONSTRAINT domain_records_kind_check
    CHECK (kind IN ('spf', 'dkim', 'dmarc', 'return_path', 'dmarc_report'));

CREATE TABLE dmarc_reports (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    domain_id uuid NOT NULL REFERENCES domains (id) ON DELETE CASCADE,
    org_name text NOT NULL,
    org_email text NOT NULL,
    report_id text NOT NULL,
    begin_at timestamptz NOT NULL,
    end_at timestamptz NOT NULL,
    policy text NOT NULL,
    received_at timestamptz NOT NULL,
    UNIQUE (domain_id, org_name, report_id)
);

CREATE INDEX dmarc_reports_end ON dmarc_reports (end_at);

CREATE TABLE dmarc_records (
    report_id uuid NOT NULL REFERENCES dmarc_reports (id) ON DELETE CASCADE,
    source_ip inet NOT NULL,
    count integer NOT NULL CHECK (count >= 0),
    disposition text NOT NULL,
    dkim text NOT NULL,
    spf text NOT NULL,
    header_from text NOT NULL,
    envelope_from text NOT NULL,
    dkim_domain text NOT NULL,
    spf_domain text NOT NULL
);

CREATE INDEX dmarc_records_report ON dmarc_records (report_id);
