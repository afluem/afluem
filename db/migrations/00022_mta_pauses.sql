-- +goose Up
ALTER TABLE mta_queue ADD COLUMN mailbox text NOT NULL DEFAULT 'other';

CREATE INDEX mta_queue_mailbox ON mta_queue (mailbox) WHERE state = 'queued';

CREATE TABLE mta_pauses (
    mailbox text PRIMARY KEY,
    paused_at timestamptz NOT NULL
);
