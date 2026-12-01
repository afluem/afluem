-- +goose Up
CREATE EXTENSION IF NOT EXISTS pg_trgm;
CREATE INDEX messages_search ON messages USING gin (search_text gin_trgm_ops);

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION messages_matching(
    range_from timestamptz, range_to timestamptz,
    states text[], mailboxes text[], sending_domains text[], patterns text[]
) RETURNS SETOF messages LANGUAGE sql STABLE AS $$
    SELECT * FROM messages m
    WHERE m.created_at >= range_from AND m.created_at < range_to
        AND (cardinality(states) = 0 OR m.state = ANY(states))
        AND (cardinality(mailboxes) = 0 OR m.mailbox = ANY(mailboxes))
        AND (cardinality(sending_domains) = 0 OR m.sending_domain = ANY(sending_domains))
        AND m.search_text LIKE COALESCE(patterns[1], '%')
        AND m.search_text LIKE ALL(patterns)
$$;
-- +goose StatementEnd
