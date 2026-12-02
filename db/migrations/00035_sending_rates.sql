-- +goose Up
ALTER TABLE api_keys ADD COLUMN messages_per_hour integer CHECK (messages_per_hour > 0);

CREATE TABLE mta_rate (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    tokens double precision NOT NULL,
    updated_at timestamptz NOT NULL
);

INSERT INTO mta_rate (tokens, updated_at) VALUES (0, now());
