-- +goose Up
ALTER TABLE tlsrpt_reports
    ADD COLUMN attempts integer NOT NULL DEFAULT 1,
    ADD COLUMN next_attempt_at timestamptz,
    DROP CONSTRAINT tlsrpt_reports_status_check,
    ADD CONSTRAINT tlsrpt_reports_status_check CHECK (status IN ('sending', 'retry', 'sent', 'no_rua', 'failed'));
