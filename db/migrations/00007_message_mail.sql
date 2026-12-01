-- +goose Up
ALTER TABLE messages
    ADD COLUMN from_address text,
    ADD COLUMN subject text,
    ADD COLUMN header_message_id text,
    ADD COLUMN sent_at timestamptz,
    ADD COLUMN headers jsonb,
    ADD COLUMN region text,
    ADD COLUMN identity text,
    ADD COLUMN configuration_set text;
