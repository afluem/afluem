-- +goose Up
CREATE TABLE request_rollups (
    bucket timestamptz NOT NULL,
    source text NOT NULL,
    operation text NOT NULL,
    status integer NOT NULL,
    actor_type text NOT NULL,
    actor_id text NOT NULL,
    actor_name text NOT NULL,
    requests bigint NOT NULL,
    duration_ms bigint NOT NULL,
    PRIMARY KEY (bucket, source, operation, status, actor_type, actor_id)
);
