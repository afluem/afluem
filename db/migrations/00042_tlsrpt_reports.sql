-- +goose Up
CREATE TABLE tlsrpt_reports (
    day date NOT NULL,
    domain text NOT NULL,
    status text NOT NULL CHECK (status IN ('sending', 'sent', 'no_rua', 'failed')),
    detail text NOT NULL DEFAULT '',
    claimed_at timestamptz NOT NULL,
    finished_at timestamptz,
    PRIMARY KEY (day, domain)
);
