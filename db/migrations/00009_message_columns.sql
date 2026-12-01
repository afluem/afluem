-- +goose Up
ALTER TABLE messages
    ADD COLUMN mailbox text,
    ADD COLUMN sending_domain text,
    ADD COLUMN last_reply_code integer,
    ADD COLUMN last_reply_enhanced text,
    ADD COLUMN last_reply_category text,
    ADD COLUMN last_reply_at timestamptz,
    ADD COLUMN created_at timestamptz GENERATED ALWAYS AS (COALESCE(sent_at, first_event_at)) STORED,
    ADD COLUMN search_text text GENERATED ALWAYS AS (
        lower(id::text || ' ' || recipient || ' ' || COALESCE(subject, '') || ' ' || provider_message_id || ' ' || COALESCE(header_message_id, ''))
    ) STORED;

UPDATE messages SET
    mailbox = CASE lower(split_part(recipient, '@', 2))
        WHEN 'gmail.com' THEN 'gmail' WHEN 'googlemail.com' THEN 'gmail'
        WHEN 'outlook.com' THEN 'outlook' WHEN 'hotmail.com' THEN 'outlook' WHEN 'live.com' THEN 'outlook' WHEN 'msn.com' THEN 'outlook'
        WHEN 'yahoo.com' THEN 'yahoo' WHEN 'ymail.com' THEN 'yahoo' WHEN 'rocketmail.com' THEN 'yahoo'
        WHEN 'icloud.com' THEN 'icloud' WHEN 'me.com' THEN 'icloud' WHEN 'mac.com' THEN 'icloud'
        WHEN 'proton.me' THEN 'proton' WHEN 'protonmail.com' THEN 'proton' WHEN 'pm.me' THEN 'proton'
        ELSE 'other' END,
    sending_domain = lower(CASE
        WHEN identity LIKE '%@%' THEN split_part(identity, '@', 2)
        WHEN identity IS NOT NULL THEN identity
        ELSE split_part(COALESCE(from_address, ''), '@', 2) END);

UPDATE messages m SET last_reply_code = e.reply_code, last_reply_enhanced = e.reply_enhanced,
    last_reply_category = e.category, last_reply_at = e.occurred_at
FROM (
    SELECT DISTINCT ON (connection_id, provider_message_id, recipient)
        connection_id, provider_message_id, recipient, reply_code, reply_enhanced, category, occurred_at
    FROM delivery_events WHERE reply_code IS NOT NULL
    ORDER BY connection_id, provider_message_id, recipient, occurred_at DESC, id DESC
) e
WHERE e.connection_id = m.connection_id AND e.provider_message_id = m.provider_message_id AND e.recipient = m.recipient;

CREATE INDEX messages_created ON messages (created_at DESC, id DESC);

-- +goose StatementBegin
CREATE FUNCTION messages_matching(
    range_from timestamptz, range_to timestamptz,
    states text[], mailboxes text[], sending_domains text[], patterns text[]
) RETURNS SETOF messages LANGUAGE sql STABLE AS $$
    SELECT * FROM messages m
    WHERE m.created_at >= range_from AND m.created_at < range_to
        AND (cardinality(states) = 0 OR m.state = ANY(states))
        AND (cardinality(mailboxes) = 0 OR m.mailbox = ANY(mailboxes))
        AND (cardinality(sending_domains) = 0 OR m.sending_domain = ANY(sending_domains))
        AND m.search_text LIKE ALL(patterns)
$$;
-- +goose StatementEnd
