-- +goose Up
ALTER TABLE provider_connections
    ALTER COLUMN account_id DROP NOT NULL,
    ALTER COLUMN region DROP NOT NULL,
    ALTER COLUMN external_id DROP NOT NULL,
    ALTER COLUMN queue_url DROP NOT NULL;

ALTER TABLE provider_connections
    ADD CONSTRAINT provider_connections_account_fields
    CHECK (provider = 'afluem' OR (account_id IS NOT NULL AND region IS NOT NULL AND external_id IS NOT NULL AND queue_url IS NOT NULL));

CREATE UNIQUE INDEX provider_connections_afluem ON provider_connections (provider) WHERE provider = 'afluem';
