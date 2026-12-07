-- +goose NO TRANSACTION
-- +goose Up
DROP INDEX CONCURRENTLY IF EXISTS ips_node;
CREATE INDEX CONCURRENTLY ips_node ON ips (node_id);

DROP INDEX CONCURRENTLY IF EXISTS mta_queue_body;
CREATE INDEX CONCURRENTLY mta_queue_body ON mta_queue (body_id);

DROP INDEX CONCURRENTLY IF EXISTS mta_queue_head;
CREATE INDEX CONCURRENTLY mta_queue_head ON mta_queue (pool_id, next_attempt_at) WHERE state = 'queued';

DROP INDEX CONCURRENTLY IF EXISTS mta_queue_lane;
CREATE INDEX CONCURRENTLY mta_queue_lane ON mta_queue (pool_id, destination, sending_domain, next_attempt_at) WHERE state = 'queued';

DROP INDEX CONCURRENTLY IF EXISTS mta_queue_expiry;
CREATE INDEX CONCURRENTLY mta_queue_expiry ON mta_queue (created_at) WHERE state = 'queued';

DROP INDEX CONCURRENTLY IF EXISTS mta_queue_node_sending;
CREATE INDEX CONCURRENTLY mta_queue_node_sending ON mta_queue (node_id, pool_id, destination) WHERE state = 'sending';

DROP INDEX CONCURRENTLY IF EXISTS mta_queue_due;
DROP INDEX CONCURRENTLY IF EXISTS mta_queue_sending;

DROP INDEX CONCURRENTLY IF EXISTS ip_sends_hour;
CREATE INDEX CONCURRENTLY ip_sends_hour ON ip_sends (hour);

DROP INDEX CONCURRENTLY IF EXISTS webhook_deliveries_endpoint;
CREATE INDEX CONCURRENTLY webhook_deliveries_endpoint ON webhook_deliveries (webhook_id, next_attempt_at) WHERE state = 'queued';
