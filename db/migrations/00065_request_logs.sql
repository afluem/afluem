-- +goose Up
CREATE TABLE request_logs (
    id text NOT NULL,
    at timestamptz NOT NULL,
    source text NOT NULL CHECK (source IN ('api_key', 'console', 'mcp', 'smtp')),
    method text NOT NULL,
    path text NOT NULL,
    operation text NOT NULL DEFAULT '',
    status integer NOT NULL,
    duration_ms integer NOT NULL,
    actor_type text NOT NULL DEFAULT '' CHECK (actor_type IN ('', 'api_key', 'user', 'mcp_client')),
    actor_id text NOT NULL DEFAULT '',
    actor_name text NOT NULL DEFAULT '',
    on_behalf_of text NOT NULL DEFAULT '',
    ip text NOT NULL DEFAULT '',
    user_agent text NOT NULL DEFAULT '',
    query text NOT NULL DEFAULT '',
    message_ids text[] NOT NULL DEFAULT '{}',
    request_headers jsonb NOT NULL DEFAULT '{}',
    request_body text,
    request_truncated boolean NOT NULL DEFAULT false,
    response_headers jsonb NOT NULL DEFAULT '{}',
    response_body text,
    response_truncated boolean NOT NULL DEFAULT false,
    PRIMARY KEY (at, id)
) PARTITION BY RANGE (at);

ALTER TABLE request_logs ALTER COLUMN request_body SET COMPRESSION lz4;
ALTER TABLE request_logs ALTER COLUMN response_body SET COMPRESSION lz4;

CREATE INDEX request_logs_actor ON request_logs (actor_id, at) WHERE actor_id <> '';
