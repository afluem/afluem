-- +goose Up
ALTER TABLE ips
    ADD COLUMN paused_at timestamptz,
    ADD COLUMN paused_reason text;
