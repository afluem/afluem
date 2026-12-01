-- +goose Up
ALTER TABLE provider_connections
    ADD COLUMN smtp_host text,
    ADD COLUMN smtp_port integer,
    ADD COLUMN smtp_username text,
    ADD COLUMN smtp_password_file text,
    ADD COLUMN ses_configuration_set text,
    ADD COLUMN bounce_domain text,
    ADD COLUMN send_rate double precision,
    ADD COLUMN max_send_rate double precision,
    ADD COLUMN send_tokens double precision,
    ADD COLUMN send_tokens_at timestamptz,
    ADD COLUMN send_paused_at timestamptz,
    ADD COLUMN send_paused_reason text;

ALTER TABLE provider_connections
    ADD CONSTRAINT provider_connections_mode_check_v2 CHECK (mode IN ('observe', 'send')) NOT VALID;
ALTER TABLE provider_connections VALIDATE CONSTRAINT provider_connections_mode_check_v2;
ALTER TABLE provider_connections DROP CONSTRAINT provider_connections_mode_check;

CREATE TABLE sends (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    key text NOT NULL UNIQUE,
    connection_id uuid NOT NULL REFERENCES provider_connections (id),
    version integer NOT NULL CHECK (version > 0),
    subject text NOT NULL,
    html text NOT NULL,
    text text NOT NULL,
    from_address text NOT NULL,
    reply_to text,
    topic text,
    scheduled_at timestamptz,
    local_time boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE outbox (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    connection_id uuid NOT NULL REFERENCES provider_connections (id),
    send_id uuid NOT NULL REFERENCES sends (id),
    recipient text NOT NULL,
    merge jsonb NOT NULL DEFAULT '{}',
    unsubscribe_url text,
    headers jsonb NOT NULL DEFAULT '{}',
    state text NOT NULL DEFAULT 'queued' CHECK (state IN ('queued', 'sending', 'accepted', 'failed', 'retry')),
    attempts integer NOT NULL DEFAULT 0,
    next_attempt_at timestamptz NOT NULL,
    claimed_at timestamptz,
    last_reply_code integer,
    last_reply_enhanced text,
    last_reply_text text,
    last_error text,
    provider_message_id text,
    created_at timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz,
    UNIQUE (send_id, recipient)
);

CREATE INDEX outbox_due ON outbox (connection_id, next_attempt_at) WHERE state IN ('queued', 'retry');
CREATE INDEX outbox_sending ON outbox (claimed_at) WHERE state = 'sending';

ALTER TABLE messages ADD COLUMN outbox_id uuid REFERENCES outbox (id);

CREATE INDEX messages_connection_time ON messages (connection_id, first_event_at);
CREATE INDEX delivery_events_connection_time ON delivery_events (connection_id, occurred_at);
