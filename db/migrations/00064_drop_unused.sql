-- +goose Up
ALTER TABLE messages DROP COLUMN outbox_id;
DROP TABLE outbox;
DROP TABLE sends;
ALTER TABLE provider_connections
    DROP COLUMN smtp_host,
    DROP COLUMN smtp_port,
    DROP COLUMN smtp_username,
    DROP COLUMN smtp_password_file,
    DROP COLUMN ses_configuration_set,
    DROP COLUMN bounce_domain,
    DROP COLUMN send_rate,
    DROP COLUMN max_send_rate,
    DROP COLUMN send_tokens,
    DROP COLUMN send_tokens_at,
    DROP COLUMN send_paused_at,
    DROP COLUMN send_paused_reason;
DROP TABLE mta_backoffs;
DROP TABLE suppressions;
DROP TABLE source_rollups;
ALTER TABLE api_keys DROP COLUMN permission;
