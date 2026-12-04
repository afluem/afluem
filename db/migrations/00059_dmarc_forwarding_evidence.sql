-- +goose Up
ALTER TABLE dmarc_records
    ADD COLUMN dkim_signatures jsonb NOT NULL DEFAULT '[]',
    ADD COLUMN override_reasons jsonb NOT NULL DEFAULT '[]',
    ADD COLUMN afluem_signed boolean NOT NULL DEFAULT false,
    ADD COLUMN receiver_forwarded boolean NOT NULL DEFAULT false;
