-- +goose Up
CREATE TABLE mta_sts_settings (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    mode text NOT NULL CHECK (mode IN ('testing', 'enforce')),
    updated_at timestamptz NOT NULL
);
