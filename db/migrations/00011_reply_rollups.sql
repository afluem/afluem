-- +goose Up
CREATE TABLE reply_rollups (
    bucket timestamptz NOT NULL,
    mailbox text NOT NULL,
    sending_domain text NOT NULL,
    code integer NOT NULL,
    enhanced text NOT NULL,
    category text NOT NULL,
    attempts bigint NOT NULL DEFAULT 0,
    deferred_first bigint NOT NULL DEFAULT 0,
    last_seen_at timestamptz NOT NULL,
    PRIMARY KEY (bucket, mailbox, sending_domain, code, enhanced, category)
) WITH (fillfactor = 90);

CREATE INDEX delivery_events_reply ON delivery_events (reply_code, reply_enhanced, occurred_at) WHERE reply_code IS NOT NULL;
