-- +goose Up
ALTER TABLE reply_rollups
    ADD COLUMN shard smallint NOT NULL DEFAULT 0,
    DROP CONSTRAINT reply_rollups_pkey,
    ADD PRIMARY KEY (bucket, mailbox, sending_domain, code, enhanced, category, shard);
