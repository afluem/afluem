-- +goose Up
CREATE SEQUENCE ips_number_seq;

ALTER TABLE ips
    ADD COLUMN number integer NOT NULL DEFAULT nextval('ips_number_seq'),
    ADD COLUMN hostname text UNIQUE,
    ADD COLUMN ptr_requested_at timestamptz;

ALTER SEQUENCE ips_number_seq OWNED BY ips.number;
