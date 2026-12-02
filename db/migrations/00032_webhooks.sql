-- +goose Up
CREATE TABLE webhooks (
    id uuid PRIMARY KEY,
    url text NOT NULL,
    events text[] NOT NULL,
    secret bytea NOT NULL,
    secret_hint text NOT NULL,
    disabled_at timestamptz,
    disabled_reason text CHECK (disabled_reason IN ('failing', 'operator')),
    created_at timestamptz NOT NULL
);
