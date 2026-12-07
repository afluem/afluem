-- +goose Up
CREATE TABLE mta_nodes (
    id text PRIMARY KEY,
    instance uuid NOT NULL,
    network_interface_id text,
    started_at timestamptz NOT NULL,
    seen_at timestamptz NOT NULL,
    settings jsonb NOT NULL DEFAULT '{}'
);

CREATE TABLE leases (
    name text PRIMARY KEY,
    holder text NOT NULL,
    expires_at timestamptz NOT NULL
);

CREATE UNIQUE INDEX mta_nodes_interface ON mta_nodes (network_interface_id) WHERE network_interface_id IS NOT NULL;

ALTER TABLE ips ADD COLUMN node_id text;
ALTER TABLE ips ADD CONSTRAINT ips_node_fk FOREIGN KEY (node_id) REFERENCES mta_nodes (id) ON DELETE SET NULL NOT VALID;

CREATE TABLE mta_bodies (
    id uuid PRIMARY KEY,
    raw bytea NOT NULL,
    track_host text,
    track_opens boolean NOT NULL DEFAULT false,
    track_clicks boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX mta_bodies_created ON mta_bodies (created_at);

INSERT INTO mta_bodies (id, raw, created_at) SELECT id, raw, created_at FROM mta_queue;

ALTER TABLE mta_queue ADD COLUMN node_id text;
ALTER TABLE mta_queue ADD COLUMN body_id uuid;
ALTER TABLE mta_queue ADD COLUMN destination text NOT NULL DEFAULT '';
UPDATE mta_queue SET body_id = id, destination = CASE WHEN mailbox = 'other' THEN recipient_domain ELSE mailbox END;
ALTER TABLE mta_queue ALTER COLUMN destination DROP DEFAULT;
ALTER TABLE mta_queue ADD CONSTRAINT mta_queue_body_fk FOREIGN KEY (body_id) REFERENCES mta_bodies (id) NOT VALID;
ALTER TABLE mta_queue ADD CONSTRAINT mta_queue_body_present CHECK (body_id IS NOT NULL) NOT VALID;
ALTER TABLE mta_queue DROP COLUMN raw;

CREATE TABLE source_hours (
    source_type text NOT NULL,
    source_id text NOT NULL,
    hour timestamptz NOT NULL,
    sent integer NOT NULL,
    PRIMARY KEY (source_type, source_id, hour)
);

ALTER TABLE users DROP COLUMN failed_logins, DROP COLUMN failed_since;

ALTER TABLE domains ADD COLUMN open_tracking boolean NOT NULL DEFAULT false;
ALTER TABLE domains ADD COLUMN click_tracking boolean NOT NULL DEFAULT false;
ALTER TABLE domains ADD COLUMN tracking_subdomain text NOT NULL DEFAULT 'click';

ALTER TABLE domain_records DROP CONSTRAINT domain_records_kind_check;
ALTER TABLE domain_records ADD CONSTRAINT domain_records_kind_check
    CHECK (kind IN ('spf', 'dkim', 'dmarc', 'return_path', 'tracking', 'mta_sts', 'mta_sts_host', 'tls_rpt', 'dmarc_report')) NOT VALID;

CREATE TABLE tracking_events (
    id bigint NOT NULL DEFAULT nextval('delivery_events_id_seq'),
    at timestamptz NOT NULL,
    queue_id uuid NOT NULL,
    type text NOT NULL CHECK (type IN ('opened', 'clicked')),
    link integer,
    url text,
    user_agent text NOT NULL DEFAULT '',
    ip text NOT NULL DEFAULT '',
    machine text CHECK (machine IN ('apple_mpp', 'scanner', 'prefetch')),
    processed_at timestamptz,
    PRIMARY KEY (at, id)
) PARTITION BY RANGE (at);

ALTER TABLE tracking_events ALTER COLUMN url SET COMPRESSION lz4;

CREATE INDEX tracking_events_queue ON tracking_events (queue_id, at);
CREATE INDEX tracking_events_pending ON tracking_events (at, id) WHERE processed_at IS NULL;

CREATE TABLE message_engagement (
    message_id uuid PRIMARY KEY REFERENCES messages (id) ON DELETE CASCADE,
    opens integer NOT NULL DEFAULT 0,
    clicks integer NOT NULL DEFAULT 0,
    machine_opens integer NOT NULL DEFAULT 0,
    machine_clicks integer NOT NULL DEFAULT 0,
    opened_at timestamptz,
    clicked_at timestamptz,
    last_event_at timestamptz NOT NULL
);

CREATE TABLE engagement_rollups (
    hour timestamptz NOT NULL,
    sending_domain text NOT NULL,
    source_type text NOT NULL DEFAULT '',
    source_id text NOT NULL DEFAULT '',
    opens bigint NOT NULL DEFAULT 0,
    unique_opens bigint NOT NULL DEFAULT 0,
    machine_opens bigint NOT NULL DEFAULT 0,
    clicks bigint NOT NULL DEFAULT 0,
    unique_clicks bigint NOT NULL DEFAULT 0,
    machine_clicks bigint NOT NULL DEFAULT 0,
    PRIMARY KEY (hour, sending_domain, source_type, source_id)
);

ALTER TABLE dmarc_records DROP COLUMN dkim_domain, DROP COLUMN spf_domain, DROP COLUMN dkim_result, DROP COLUMN spf_result,
    DROP COLUMN dkim_signatures, DROP COLUMN override_reasons;
ALTER TABLE ips DROP COLUMN ptr_checked_at;

-- +goose StatementBegin
CREATE FUNCTION pg_temp.uuid_bound(d date) RETURNS text LANGUAGE sql IMMUTABLE AS $$
    SELECT substr(h, 1, 8) || '-' || substr(h, 9, 4) || '-0000-0000-000000000000'
    FROM (SELECT lpad(to_hex((extract(epoch FROM d::timestamp) * 1000)::bigint), 12, '0') AS h) x
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION pg_temp.day_partitions(parent text, by_uuid boolean, days date[]) RETURNS void LANGUAGE plpgsql AS $$
DECLARE
    d date;
BEGIN
    FOREACH d IN ARRAY days LOOP
        EXECUTE format('CREATE TABLE IF NOT EXISTS %I PARTITION OF %I FOR VALUES FROM (%L) TO (%L)',
            parent || '_' || to_char(d, 'YYYYMMDD'), parent,
            CASE WHEN by_uuid THEN pg_temp.uuid_bound(d) ELSE to_char(d, 'YYYY-MM-DD') || ' 00:00:00+00' END,
            CASE WHEN by_uuid THEN pg_temp.uuid_bound(d + 1) ELSE to_char(d + 1, 'YYYY-MM-DD') || ' 00:00:00+00' END);
    END LOOP;
END
$$;
-- +goose StatementEnd

DROP FUNCTION messages_matching(timestamptz, timestamptz, text[], text[], text[], text[], text[], text[]);
ALTER TABLE mta_sessions DROP CONSTRAINT mta_sessions_message_id_fkey;
ALTER TABLE message_engagement DROP CONSTRAINT message_engagement_message_id_fkey;
ALTER TABLE suppression_records DROP CONSTRAINT suppression_records_message_id_fkey;

ALTER TABLE messages RENAME TO messages_legacy;
ALTER TABLE mta_sessions RENAME TO mta_sessions_legacy;
ALTER TABLE message_engagement RENAME TO message_engagement_legacy;
ALTER TABLE delivery_events RENAME TO delivery_events_legacy;

CREATE TEMP TABLE message_ids ON COMMIT DROP AS
SELECT id AS old, uuidv7(created_at - clock_timestamp()) AS new FROM messages_legacy;
UPDATE message_ids SET new = old WHERE uuid_extract_version(old) = 7;

CREATE TABLE messages (
    id uuid NOT NULL DEFAULT uuidv7(),
    connection_id uuid NOT NULL REFERENCES provider_connections (id),
    provider_message_id text NOT NULL,
    recipient text NOT NULL,
    state text NOT NULL,
    external boolean NOT NULL,
    first_event_at timestamptz NOT NULL,
    last_event_at timestamptz NOT NULL,
    from_address text,
    subject text,
    header_message_id text,
    sent_at timestamptz,
    headers jsonb,
    region text,
    identity text,
    configuration_set text,
    mailbox text,
    sending_domain text,
    last_reply_code integer,
    last_reply_enhanced text,
    last_reply_category text,
    last_reply_at timestamptz,
    created_at timestamptz GENERATED ALWAYS AS (COALESCE(sent_at, first_event_at)) STORED,
    source_type text,
    source_id text,
    ip_pool_id uuid REFERENCES ip_pools (id) ON DELETE SET NULL
) PARTITION BY RANGE (id);

CREATE TABLE mta_sessions (
    id bigint GENERATED ALWAYS AS IDENTITY,
    message_id uuid NOT NULL,
    started_at timestamptz NOT NULL,
    mx text NOT NULL,
    ip text NOT NULL,
    tls text,
    reply_code integer,
    reply_enhanced text,
    reply_category text,
    reply_text text NOT NULL,
    duration_ms double precision NOT NULL,
    next_attempt_at timestamptz,
    transcript jsonb NOT NULL
) PARTITION BY RANGE (message_id);

CREATE TABLE message_engagement (
    message_id uuid NOT NULL,
    opens integer NOT NULL DEFAULT 0,
    clicks integer NOT NULL DEFAULT 0,
    machine_opens integer NOT NULL DEFAULT 0,
    machine_clicks integer NOT NULL DEFAULT 0,
    opened_at timestamptz,
    clicked_at timestamptz,
    last_event_at timestamptz NOT NULL
) PARTITION BY RANGE (message_id);

CREATE SEQUENCE event_ids;
SELECT setval('event_ids', greatest(
    (SELECT max(id) FROM delivery_events_legacy), (SELECT max(id) FROM tracking_events), 1));
ALTER TABLE tracking_events ALTER COLUMN id SET DEFAULT nextval('event_ids');

CREATE TABLE delivery_events (
    id bigint NOT NULL DEFAULT nextval('event_ids'),
    message_id uuid NOT NULL,
    connection_id uuid NOT NULL REFERENCES provider_connections (id),
    key text NOT NULL,
    source text NOT NULL,
    type text NOT NULL,
    provider_message_id text NOT NULL,
    recipient text NOT NULL,
    occurred_at timestamptz NOT NULL,
    received_at timestamptz NOT NULL DEFAULT now(),
    reply_code integer,
    reply_enhanced text,
    reply_text text,
    bounce_type text,
    feedback_type text,
    failure text,
    category text,
    retry text,
    suppression text,
    rules_version integer,
    region text,
    identity text,
    configuration_set text
) PARTITION BY RANGE (message_id);

SELECT pg_temp.day_partitions(t, t NOT IN ('tracking_events', 'request_logs'), ARRAY(
    SELECT DISTINCT (now() AT TIME ZONE 'UTC')::date + g FROM generate_series(-1, 7) g
)) FROM unnest(ARRAY['messages', 'mta_sessions', 'message_engagement', 'delivery_events', 'tracking_events', 'request_logs']) t;
SELECT pg_temp.day_partitions(t, true, ARRAY(
    SELECT DISTINCT (uuid_extract_timestamp(new) AT TIME ZONE 'UTC')::date FROM message_ids
)) FROM unnest(ARRAY['messages', 'mta_sessions', 'message_engagement', 'delivery_events']) t;

INSERT INTO messages (
    id, connection_id, provider_message_id, recipient, state, external, first_event_at, last_event_at,
    from_address, subject, header_message_id, sent_at, headers, region, identity, configuration_set, mailbox,
    sending_domain, last_reply_code, last_reply_enhanced, last_reply_category, last_reply_at, source_type, source_id, ip_pool_id
)
SELECT n.new, m.connection_id, m.provider_message_id, m.recipient, m.state, m.external, m.first_event_at, m.last_event_at,
    m.from_address, m.subject, m.header_message_id, m.sent_at, m.headers, m.region, m.identity, m.configuration_set, m.mailbox,
    m.sending_domain, m.last_reply_code, m.last_reply_enhanced, m.last_reply_category, m.last_reply_at, m.source_type, m.source_id, m.ip_pool_id
FROM messages_legacy m JOIN message_ids n ON n.old = m.id;

INSERT INTO mta_sessions (message_id, started_at, mx, ip, tls, reply_code, reply_enhanced, reply_category, reply_text, duration_ms, next_attempt_at, transcript)
SELECT n.new, s.started_at, s.mx, s.ip, s.tls, s.reply_code, s.reply_enhanced, s.reply_category, s.reply_text, s.duration_ms, s.next_attempt_at, s.transcript
FROM mta_sessions_legacy s JOIN message_ids n ON n.old = s.message_id
ORDER BY s.id;

INSERT INTO message_engagement (message_id, opens, clicks, machine_opens, machine_clicks, opened_at, clicked_at, last_event_at)
SELECT n.new, e.opens, e.clicks, e.machine_opens, e.machine_clicks, e.opened_at, e.clicked_at, e.last_event_at
FROM message_engagement_legacy e JOIN message_ids n ON n.old = e.message_id;

INSERT INTO delivery_events (
    id, message_id, connection_id, key, source, type, provider_message_id, recipient, occurred_at, received_at,
    reply_code, reply_enhanced, reply_text, bounce_type, feedback_type,
    failure, category, retry, suppression, rules_version, region, identity, configuration_set
)
SELECT e.id, n.new, e.connection_id, e.key, e.source, e.type, e.provider_message_id, e.recipient, e.occurred_at, e.received_at,
    e.reply_code, e.reply_enhanced, e.reply_text, e.bounce_type, e.feedback_type,
    e.failure, e.category, e.retry, e.suppression, e.rules_version, e.region, e.identity, e.configuration_set
FROM delivery_events_legacy e
JOIN messages_legacy m ON m.connection_id = e.connection_id AND m.provider_message_id = e.provider_message_id AND m.recipient = e.recipient
JOIN message_ids n ON n.old = m.id;

UPDATE suppression_records s SET message_id = n.new FROM message_ids n WHERE s.message_id = n.old AND n.new <> n.old;
UPDATE webhook_deliveries d SET message_id = n.new FROM message_ids n WHERE d.message_id = n.old AND n.new <> n.old;

DROP TABLE messages_legacy, mta_sessions_legacy, message_engagement_legacy, delivery_events_legacy;

ALTER TABLE messages ADD PRIMARY KEY (id);
CREATE INDEX messages_provider ON messages (provider_message_id);
CREATE INDEX messages_created ON messages (created_at DESC, id DESC);
CREATE INDEX messages_deferred ON messages (created_at) WHERE state = 'deferred';
CREATE INDEX messages_ip_pool ON messages (ip_pool_id, created_at DESC) WHERE ip_pool_id IS NOT NULL;
CREATE INDEX messages_source ON messages (source_id, created_at DESC) WHERE source_id IS NOT NULL;
CREATE INDEX messages_recipient ON messages (lower(recipient) text_pattern_ops);
CREATE INDEX messages_subject ON messages (lower(subject) text_pattern_ops);
CREATE INDEX messages_header_message_id ON messages (header_message_id);

ALTER TABLE mta_sessions ADD PRIMARY KEY (message_id, started_at, id);
ALTER TABLE message_engagement ADD PRIMARY KEY (message_id);

ALTER TABLE delivery_events ADD PRIMARY KEY (message_id, id);
ALTER TABLE delivery_events ADD CONSTRAINT delivery_events_key UNIQUE (connection_id, key, message_id);
CREATE INDEX delivery_events_connection_id ON delivery_events (connection_id, id);
CREATE INDEX delivery_events_connection_region_time ON delivery_events (connection_id, region, occurred_at);
CREATE INDEX delivery_events_reply ON delivery_events (reply_code, reply_enhanced, occurred_at) WHERE reply_code IS NOT NULL;

-- +goose StatementBegin
CREATE FUNCTION messages_matching(range_from timestamptz, range_to timestamptz, states text[], mailboxes text[], sending_domains text[],
    term text, term_prefix text, term_id uuid, sources text[], pools text[], engaged text[]) RETURNS SETOF messages
LANGUAGE sql STABLE AS $$
    SELECT * FROM messages m
    WHERE m.created_at >= range_from AND m.created_at < range_to
        AND (cardinality(states) = 0 OR m.state = ANY(states))
        AND (cardinality(mailboxes) = 0 OR m.mailbox = ANY(mailboxes))
        AND (cardinality(sending_domains) = 0 OR m.sending_domain = ANY(sending_domains))
        AND (cardinality(sources) = 0 OR m.source_id = ANY(sources))
        AND (cardinality(pools) = 0 OR EXISTS (SELECT 1 FROM ip_pools p WHERE p.id = m.ip_pool_id AND p.name = ANY(pools)))
        AND (cardinality(engaged) = 0 OR EXISTS (
            SELECT 1 FROM message_engagement e
            WHERE e.message_id = m.id
                AND (('opened' = ANY(engaged) AND e.opened_at IS NOT NULL) OR ('clicked' = ANY(engaged) AND e.clicked_at IS NOT NULL))
        ))
        AND (term = '' OR m.id = term_id OR m.provider_message_id = term
            OR m.header_message_id = term OR m.header_message_id = '<' || term || '>'
            OR lower(m.recipient) LIKE term_prefix OR lower(m.subject) LIKE term_prefix)
$$;
-- +goose StatementEnd

ALTER TABLE api_keys ADD COLUMN created_by uuid;
ALTER TABLE api_keys ADD CONSTRAINT api_keys_created_by_fk FOREIGN KEY (created_by) REFERENCES users (id) ON DELETE SET NULL NOT VALID;

UPDATE saved_reports SET definition = jsonb_set(definition, '{dimensions}', (
    SELECT jsonb_agg(CASE WHEN d = '"provider"'::jsonb THEN '"mailbox"'::jsonb ELSE d END)
    FROM jsonb_array_elements(definition -> 'dimensions') d
))
WHERE definition -> 'dimensions' @> '["provider"]';

UPDATE saved_reports SET definition = jsonb_set(definition #- '{filters,provider}', '{filters,mailbox}', definition -> 'filters' -> 'provider')
WHERE definition -> 'filters' ? 'provider';
