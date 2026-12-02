-- +goose Up
ALTER TABLE messages ADD COLUMN ip_pool_id uuid REFERENCES ip_pools (id) ON DELETE SET NULL;

CREATE INDEX messages_source ON messages (source_id, created_at DESC) WHERE source_id IS NOT NULL;
CREATE INDEX messages_ip_pool ON messages (ip_pool_id, created_at DESC) WHERE ip_pool_id IS NOT NULL;

CREATE TABLE pool_sources (
    pool_id uuid NOT NULL REFERENCES ip_pools (id) ON DELETE CASCADE,
    source_type text NOT NULL,
    source_id text NOT NULL,
    last_sent_at timestamptz NOT NULL,
    PRIMARY KEY (pool_id, source_type, source_id)
);

DROP FUNCTION messages_matching(timestamptz, timestamptz, text[], text[], text[], text[]);

-- +goose StatementBegin
CREATE FUNCTION messages_matching(
    range_from timestamptz, range_to timestamptz,
    states text[], mailboxes text[], sending_domains text[], patterns text[],
    sources text[], pools text[]
) RETURNS SETOF messages LANGUAGE sql STABLE AS $$
    SELECT * FROM messages m
    WHERE m.created_at >= range_from AND m.created_at < range_to
        AND (cardinality(states) = 0 OR m.state = ANY(states))
        AND (cardinality(mailboxes) = 0 OR m.mailbox = ANY(mailboxes))
        AND (cardinality(sending_domains) = 0 OR m.sending_domain = ANY(sending_domains))
        AND (cardinality(sources) = 0 OR m.source_id = ANY(sources))
        AND (cardinality(pools) = 0 OR EXISTS (SELECT 1 FROM ip_pools p WHERE p.id = m.ip_pool_id AND p.name = ANY(pools)))
        AND m.search_text LIKE COALESCE(patterns[1], '%')
        AND m.search_text LIKE ALL(patterns)
$$;
-- +goose StatementEnd
