-- +goose Up
CREATE INDEX messages_deferred ON messages (created_at) WHERE state = 'deferred';
