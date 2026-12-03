-- +goose Up
ALTER TABLE domain_records DROP CONSTRAINT domain_records_kind_check;
ALTER TABLE domain_records ADD CONSTRAINT domain_records_kind_check
    CHECK (kind IN ('spf', 'dkim', 'dmarc', 'return_path', 'mta_sts', 'mta_sts_host', 'tls_rpt', 'dmarc_report'));
