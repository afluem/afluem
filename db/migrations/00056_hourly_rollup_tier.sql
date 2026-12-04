-- +goose Up
ALTER TABLE delivery_rollups_hourly ADD COLUMN final boolean NOT NULL DEFAULT true;

CREATE TABLE rollup_state (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    delivery_hourly_until timestamptz NOT NULL
);
