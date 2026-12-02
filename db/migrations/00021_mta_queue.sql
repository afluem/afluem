-- +goose Up
CREATE TABLE mta_queue (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    recipient text NOT NULL,
    recipient_domain text NOT NULL,
    mail_from text NOT NULL,
    sending_domain text NOT NULL,
    pool_id uuid NOT NULL REFERENCES ip_pools (id),
    raw bytea NOT NULL,
    state text NOT NULL DEFAULT 'queued' CHECK (state IN ('queued', 'sending', 'delivered', 'bounced')),
    attempts integer NOT NULL DEFAULT 0,
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    last_error text,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX mta_queue_due ON mta_queue (next_attempt_at) WHERE state = 'queued';
CREATE INDEX mta_queue_pool ON mta_queue (pool_id) WHERE state IN ('queued', 'sending');
