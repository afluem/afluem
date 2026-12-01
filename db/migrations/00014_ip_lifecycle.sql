-- +goose Up
ALTER TABLE ips
    ALTER COLUMN public_address DROP NOT NULL,
    ALTER COLUMN private_address DROP NOT NULL,
    ALTER COLUMN allocation_id DROP NOT NULL,
    ALTER COLUMN association_id DROP NOT NULL,
    ALTER COLUMN allocated_at DROP NOT NULL;

CREATE TABLE ip_drift (
    kind text NOT NULL CHECK (kind IN ('orphan', 'missing', 'association_lost', 'orphan_private')),
    address text NOT NULL,
    detail text NOT NULL,
    since timestamptz NOT NULL,
    PRIMARY KEY (kind, address)
);
