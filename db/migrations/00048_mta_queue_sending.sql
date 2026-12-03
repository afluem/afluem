-- +goose Up
CREATE INDEX mta_queue_sending ON mta_queue (pool_id, mailbox, recipient_domain) WHERE state = 'sending';
