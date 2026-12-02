-- +goose Up
CREATE TABLE mta_sts_policies (
    domain text PRIMARY KEY,
    policy_id text NOT NULL,
    mode text NOT NULL CHECK (mode IN ('enforce', 'testing', 'none')),
    mx text[] NOT NULL,
    max_age_seconds integer NOT NULL CHECK (max_age_seconds >= 0),
    fetched_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL
);
