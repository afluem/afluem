-- +goose Up
ALTER TABLE dmarc_records
    ADD COLUMN aligned_signature boolean NOT NULL DEFAULT false,
    ADD COLUMN google_default_key boolean NOT NULL DEFAULT false;

CREATE INDEX dmarc_reports_domain_end ON dmarc_reports (domain_id, end_at);
