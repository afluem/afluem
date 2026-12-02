-- +goose Up
ALTER TABLE users DROP CONSTRAINT users_role_check;
ALTER TABLE users ADD CONSTRAINT users_role_check CHECK (role IN ('admin', 'member'));

CREATE TABLE signup_domains (
    name text PRIMARY KEY,
    created_at timestamptz NOT NULL
);

CREATE TABLE signup_settings (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    sender text NOT NULL DEFAULT '',
    updated_at timestamptz NOT NULL
);

CREATE TABLE signup_codes (
    email text PRIMARY KEY,
    name text NOT NULL,
    password_hash text NOT NULL,
    code_hash bytea NOT NULL,
    attempts integer NOT NULL DEFAULT 0,
    sent_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL
);
