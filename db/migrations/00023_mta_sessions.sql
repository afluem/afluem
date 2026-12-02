-- +goose Up
CREATE TABLE mta_sessions (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    message_id uuid NOT NULL REFERENCES messages (id) ON DELETE CASCADE,
    started_at timestamptz NOT NULL,
    mx text NOT NULL,
    ip text NOT NULL,
    tls text,
    reply_code integer,
    reply_enhanced text,
    reply_category text,
    reply_text text NOT NULL,
    duration_ms double precision NOT NULL,
    next_attempt_at timestamptz,
    transcript jsonb NOT NULL
);

CREATE INDEX mta_sessions_message ON mta_sessions (message_id, started_at, id);
