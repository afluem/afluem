-- +goose Up
CREATE TABLE mta_backoffs (
    provider text PRIMARY KEY,
    mailbox text NOT NULL,
    messages_per_minute integer NOT NULL CHECK (messages_per_minute > 0),
    since timestamptz NOT NULL,
    changed_at timestamptz NOT NULL,
    until timestamptz NOT NULL,
    next_send_at timestamptz NOT NULL,
    reply_code integer NOT NULL,
    reply_enhanced text NOT NULL,
    reply_text text NOT NULL,
    remote_mta text NOT NULL
);
