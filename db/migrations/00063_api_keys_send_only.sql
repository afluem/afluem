-- +goose Up
UPDATE api_keys SET permission = 'sending_access' WHERE permission = 'full_access';
