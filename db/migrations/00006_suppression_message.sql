-- +goose Up
ALTER TABLE suppression_records ADD COLUMN message_id uuid REFERENCES messages (id);
