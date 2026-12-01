-- +goose Up
CREATE TABLE provider_connections (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    provider text NOT NULL,
    account_id text NOT NULL,
    region text NOT NULL,
    role_arn text,
    external_id text NOT NULL,
    queue_url text NOT NULL,
    mode text NOT NULL DEFAULT 'observe' CHECK (mode IN ('observe')),
    created_at timestamptz NOT NULL DEFAULT now(),
    disconnected_at timestamptz
);

CREATE INDEX provider_connections_active ON provider_connections (created_at) WHERE disconnected_at IS NULL;

CREATE TABLE messages (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    connection_id uuid NOT NULL REFERENCES provider_connections (id),
    provider_message_id text NOT NULL,
    recipient text NOT NULL,
    state text NOT NULL,
    external boolean NOT NULL,
    first_event_at timestamptz NOT NULL,
    last_event_at timestamptz NOT NULL,
    UNIQUE (connection_id, provider_message_id, recipient)
);

CREATE TABLE delivery_events (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    connection_id uuid NOT NULL REFERENCES provider_connections (id),
    key text NOT NULL,
    source text NOT NULL,
    type text NOT NULL,
    provider_message_id text NOT NULL,
    recipient text NOT NULL,
    occurred_at timestamptz NOT NULL,
    received_at timestamptz NOT NULL DEFAULT now(),
    reply_code integer,
    reply_enhanced text,
    reply_text text,
    remote_mta text,
    bounce_type text,
    bounce_subtype text,
    feedback_type text,
    failure text,
    category text,
    retry text,
    suppression text,
    classification_code text,
    rules_version integer,
    UNIQUE (connection_id, key)
);

CREATE INDEX delivery_events_message ON delivery_events (connection_id, provider_message_id, recipient);

CREATE TABLE suppressions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    address text NOT NULL UNIQUE,
    reason text NOT NULL CHECK (reason IN ('bounced', 'complained', 'manual')),
    evidence text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    lifted_at timestamptz
);
