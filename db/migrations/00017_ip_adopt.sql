-- +goose Up
ALTER TABLE ips
    ADD COLUMN managed_by text NOT NULL DEFAULT 'afluem' CHECK (managed_by IN ('afluem', 'external'));
