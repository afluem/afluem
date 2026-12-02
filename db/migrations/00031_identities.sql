-- +goose Up
CREATE TABLE identities (
    provider text NOT NULL CHECK (provider IN ('github', 'google')),
    subject text NOT NULL,
    user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    email text NOT NULL,
    created_at timestamptz NOT NULL,
    PRIMARY KEY (provider, subject)
);

CREATE INDEX identities_user ON identities (user_id);
