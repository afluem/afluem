-- +goose Up
CREATE TABLE source_rollups (
    bucket timestamptz NOT NULL,
    source_type text NOT NULL,
    source_id text NOT NULL,
    sent bigint NOT NULL DEFAULT 0,
    delivered bigint NOT NULL DEFAULT 0,
    deferred bigint NOT NULL DEFAULT 0,
    returned bigint NOT NULL DEFAULT 0,
    PRIMARY KEY (bucket, source_type, source_id)
) WITH (fillfactor = 90);
