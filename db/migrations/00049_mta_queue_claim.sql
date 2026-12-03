-- +goose Up
ALTER TABLE mta_queue ADD COLUMN claim text;
