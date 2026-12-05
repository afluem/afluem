-- +goose Up
ALTER TABLE oauth_tokens ADD COLUMN used_at timestamptz;
CREATE INDEX oauth_grants_client_user ON oauth_grants (client_id, user_id) WHERE revoked_at IS NULL;
