-- +goose Up
ALTER TABLE request_logs ADD COLUMN grant_id text NOT NULL DEFAULT '';
