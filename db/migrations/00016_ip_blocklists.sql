-- +goose Up
CREATE TABLE ip_blocklists (
    ip_id uuid NOT NULL REFERENCES ips (id) ON DELETE CASCADE,
    zone text NOT NULL,
    listed boolean NOT NULL,
    answer text NOT NULL DEFAULT '',
    checked_at timestamptz NOT NULL,
    PRIMARY KEY (ip_id, zone)
);
