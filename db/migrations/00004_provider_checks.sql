-- +goose Up
CREATE TABLE provider_setups (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    provider text NOT NULL,
    mode text NOT NULL DEFAULT 'observe' CHECK (mode IN ('observe', 'send')),
    external_id text NOT NULL,
    credentials text CHECK (credentials IN ('role', 'instance')),
    role_arn text,
    account_id text,
    regions text[] NOT NULL DEFAULT '{}',
    verified_at timestamptz,
    event_route text CHECK (event_route IN ('sns', 'eventbridge')),
    queue_url text,
    configuration_sets text[] NOT NULL DEFAULT '{}',
    event_destinations jsonb NOT NULL DEFAULT '[]',
    messages_in_queue integer,
    queue_polled_at timestamptz,
    next_check_at timestamptz,
    created_by text,
    created_at timestamptz NOT NULL DEFAULT now(),
    disconnected_at timestamptz
);

CREATE INDEX provider_setups_due ON provider_setups (next_check_at)
    WHERE disconnected_at IS NULL AND verified_at IS NOT NULL;

INSERT INTO provider_setups (
    id, provider, mode, external_id, credentials, role_arn, account_id, regions,
    verified_at, queue_url, created_at, disconnected_at
)
SELECT
    id, provider, mode, external_id,
    CASE WHEN role_arn IS NULL THEN 'instance' ELSE 'role' END,
    role_arn, account_id, ARRAY[region],
    created_at, queue_url, created_at, disconnected_at
FROM provider_connections;

CREATE TABLE provider_check_runs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    connection_id uuid NOT NULL REFERENCES provider_setups (id),
    ran_at timestamptz NOT NULL DEFAULT now(),
    trigger text NOT NULL CHECK (trigger IN ('connect', 'schedule', 'verify_now')),
    passed boolean NOT NULL,
    checks jsonb NOT NULL
);

CREATE INDEX provider_check_runs_connection ON provider_check_runs (connection_id, ran_at);

CREATE TABLE provider_region_health (
    connection_id uuid NOT NULL REFERENCES provider_setups (id),
    region text NOT NULL,
    production boolean NOT NULL,
    sending_enabled boolean NOT NULL,
    enforcement_status text NOT NULL,
    sent_last_24h bigint NOT NULL,
    max_24h_send bigint NOT NULL,
    max_send_rate double precision NOT NULL,
    bounce_rate double precision,
    complaint_rate double precision,
    identities jsonb NOT NULL DEFAULT '[]',
    checked_at timestamptz NOT NULL,
    PRIMARY KEY (connection_id, region)
);

ALTER TABLE delivery_events
    ADD COLUMN region text,
    ADD COLUMN identity text,
    ADD COLUMN configuration_set text;

CREATE INDEX delivery_events_connection_id ON delivery_events (connection_id, id);
CREATE INDEX delivery_events_connection_region_time ON delivery_events (connection_id, region, occurred_at);
