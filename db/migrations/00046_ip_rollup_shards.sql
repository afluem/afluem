-- +goose Up
ALTER TABLE ip_rollups
    ADD COLUMN shard smallint NOT NULL DEFAULT 0,
    DROP CONSTRAINT ip_rollups_pkey,
    ADD PRIMARY KEY (ip_id, hour, mailbox, shard);

ALTER TABLE ip_sends
    ADD COLUMN shard smallint NOT NULL DEFAULT 0,
    DROP CONSTRAINT ip_sends_pkey,
    ADD PRIMARY KEY (ip_id, hour, shard);
