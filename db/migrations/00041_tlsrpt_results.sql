-- +goose Up
CREATE TABLE tlsrpt_results (
    day date NOT NULL,
    domain text NOT NULL,
    policy_type text NOT NULL CHECK (policy_type IN ('sts', 'no-policy-found')),
    policy_id text NOT NULL,
    result text NOT NULL,
    sending_ip text NOT NULL,
    mx_host text NOT NULL,
    sessions bigint NOT NULL CHECK (sessions > 0),
    PRIMARY KEY (day, domain, policy_type, policy_id, result, sending_ip, mx_host)
);
