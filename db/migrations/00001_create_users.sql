-- +goose Up
CREATE TABLE users (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    email            TEXT NOT NULL,
    password_hash    TEXT NOT NULL,
    display_name     TEXT NOT NULL,
    experience_level TEXT NOT NULL DEFAULT 'beginner'
                        CHECK (experience_level IN ('beginner', 'intermediate', 'advanced')),
    role             TEXT NOT NULL DEFAULT 'user'
                        CHECK (role IN ('user', 'admin')),
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX users_email_lower ON users (lower(email));

-- +goose Down
DROP TABLE IF EXISTS users;
