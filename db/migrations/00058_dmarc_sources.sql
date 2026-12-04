-- +goose Up
ALTER TABLE dmarc_records
    ADD COLUMN dkim_result text NOT NULL DEFAULT '',
    ADD COLUMN spf_result text NOT NULL DEFAULT '';

CREATE TABLE dmarc_source_names (
    source_ip inet PRIMARY KEY,
    ptr text,
    confirmed boolean NOT NULL DEFAULT false,
    looked_up_at timestamptz NOT NULL,
    last_error text
);

CREATE INDEX dmarc_records_source_ip ON dmarc_records (source_ip);
