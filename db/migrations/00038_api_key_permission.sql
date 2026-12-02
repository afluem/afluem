-- +goose Up
ALTER TABLE api_keys ADD COLUMN permission text NOT NULL DEFAULT 'sending_access'
    CHECK (permission IN ('sending_access', 'full_access'));
