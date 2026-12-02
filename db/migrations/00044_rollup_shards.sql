-- +goose Up
ALTER TABLE delivery_rollups
    ADD COLUMN shard smallint NOT NULL DEFAULT 0,
    DROP CONSTRAINT delivery_rollups_pkey,
    ADD PRIMARY KEY (bucket, mailbox, sending_domain, shard);

ALTER TABLE source_rollups
    ADD COLUMN shard smallint NOT NULL DEFAULT 0,
    DROP CONSTRAINT source_rollups_pkey,
    ADD PRIMARY KEY (bucket, source_type, source_id, shard);
