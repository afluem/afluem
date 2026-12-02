-- +goose Up
CREATE TABLE ip_rollups (
    ip_id uuid NOT NULL REFERENCES ips (id) ON DELETE CASCADE,
    hour timestamptz NOT NULL,
    mailbox text NOT NULL,
    delivered integer NOT NULL DEFAULT 0,
    deferred integer NOT NULL DEFAULT 0,
    returned integer NOT NULL DEFAULT 0,
    PRIMARY KEY (ip_id, hour, mailbox)
);
