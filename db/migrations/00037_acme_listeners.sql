-- +goose Up
CREATE TABLE acme_cache (
    key text PRIMARY KEY,
    sealed bytea NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE listeners (
    name text PRIMARY KEY CHECK (name IN ('smtp', 'submission', 'submissions')),
    address text NOT NULL,
    port integer NOT NULL,
    tls text NOT NULL,
    auth text NOT NULL,
    max_message_bytes bigint NOT NULL,
    seen_at timestamptz NOT NULL
);
