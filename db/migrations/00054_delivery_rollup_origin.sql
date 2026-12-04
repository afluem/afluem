-- +goose Up
ALTER TABLE delivery_rollups
    ADD COLUMN source_type text NOT NULL DEFAULT '',
    ADD COLUMN source_id text NOT NULL DEFAULT '',
    ADD COLUMN ip_pool text NOT NULL DEFAULT '',
    ADD COLUMN delivered_tls bigint NOT NULL DEFAULT 0,
    ADD COLUMN attempts_1 bigint NOT NULL DEFAULT 0,
    ADD COLUMN attempts_2 bigint NOT NULL DEFAULT 0,
    ADD COLUMN attempts_3_5 bigint NOT NULL DEFAULT 0,
    ADD COLUMN attempts_6_plus bigint NOT NULL DEFAULT 0,
    DROP CONSTRAINT delivery_rollups_pkey,
    ADD PRIMARY KEY (bucket, mailbox, sending_domain, source_type, source_id, ip_pool, shard);

