-- +goose Up
ALTER TABLE ips ADD COLUMN warmed boolean NOT NULL DEFAULT false;

CREATE TABLE ip_sends (
    ip_id uuid NOT NULL REFERENCES ips (id) ON DELETE CASCADE,
    hour timestamptz NOT NULL,
    sent integer NOT NULL,
    PRIMARY KEY (ip_id, hour)
);
