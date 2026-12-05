-- Customer data populated by the seed: users, channel consents and behavioural events.

-- +goose Up
CREATE TABLE cities (
    code text PRIMARY KEY CHECK (code ~ '^[a-z]+$'),   -- ASCII lower case: 'istanbul'
    name text NOT NULL                                 -- display name: 'İstanbul'
);

CREATE TABLE users (
    id          bigserial PRIMARY KEY,
    first_name  text        NOT NULL,
    last_name   text        NOT NULL,
    email       text,                    -- may be NULL, empty or malformed (seeded on purpose)
    phone       text,                    -- expected E.164; may be NULL, empty or malformed
    city_code   text        NOT NULL REFERENCES cities (code),
    language    text        NOT NULL DEFAULT 'tr',
    created_at  timestamptz NOT NULL,
    updated_at  timestamptz NOT NULL
);
CREATE INDEX users_city_code_idx ON users (city_code);

-- A missing row means "no consent" for that channel.
CREATE TABLE user_consents (
    user_id    bigint      NOT NULL REFERENCES users (id),
    channel    text        NOT NULL CHECK (channel IN ('sms', 'email')),
    status     text        NOT NULL CHECK (status IN ('granted', 'revoked')),
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (user_id, channel)
);

CREATE TABLE events (
    id          bigserial PRIMARY KEY,
    user_id     bigint        NOT NULL REFERENCES users (id),
    type        text          NOT NULL CHECK (type IN ('cart_add', 'purchase', 'page_view')),
    amount      numeric(12, 2) CHECK (amount IS NULL OR amount >= 0),
    occurred_at timestamptz   NOT NULL
);
CREATE INDEX events_type_time_user_idx ON events (type, occurred_at, user_id);
CREATE INDEX events_user_type_time_idx ON events (user_id, type, occurred_at);

-- +goose Down
DROP TABLE events;
DROP TABLE user_consents;
DROP TABLE users;
DROP TABLE cities;
