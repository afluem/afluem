-- +goose Up
ALTER TABLE api_keys ADD COLUMN permission text NOT NULL DEFAULT 'sending_access';
ALTER TABLE api_keys ADD CONSTRAINT api_keys_permission CHECK (permission IN ('sending_access', 'full_access')) NOT VALID;
ALTER TABLE webhooks ADD COLUMN format text NOT NULL DEFAULT 'afluem';
