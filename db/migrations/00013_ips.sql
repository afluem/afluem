-- +goose Up
CREATE TABLE ip_pools (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name text NOT NULL UNIQUE,
    created_at timestamptz NOT NULL DEFAULT now()
);

INSERT INTO ip_pools (name) VALUES ('default');

CREATE TABLE ips (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    pool_id uuid NOT NULL REFERENCES ip_pools (id),
    public_address text NOT NULL UNIQUE,
    private_address text NOT NULL,
    network_interface_id text NOT NULL,
    allocation_id text NOT NULL,
    association_id text NOT NULL,
    state text NOT NULL DEFAULT 'provisioning' CHECK (state IN ('provisioning', 'active', 'warming', 'paused')),
    allocated_at timestamptz NOT NULL,
    reverse_dns_at timestamptz,
    spf_at timestamptz,
    blocklists_at timestamptz,
    warmup_started_at timestamptz,
    ptr text,
    ptr_checked_at timestamptz,
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    last_error text,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX ips_provisioning ON ips (next_attempt_at) WHERE state = 'provisioning';
