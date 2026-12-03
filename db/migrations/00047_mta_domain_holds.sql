-- +goose Up
CREATE TABLE mta_domain_holds (
    sending_domain text NOT NULL,
    provider text NOT NULL,
    since timestamptz NOT NULL,
    until timestamptz NOT NULL,
    rule text NOT NULL,
    reply text NOT NULL,
    PRIMARY KEY (sending_domain, provider)
);
