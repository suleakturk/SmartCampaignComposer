-- Mock provider state (database "provider"). A record is written in the same
-- transaction that accepts or finally rejects a message, so acceptance and the
-- idempotency record can never diverge. See docs/ARCHITECTURE.md §7.8.

-- +goose Up
CREATE TABLE idempotency_records (
    idempotency_key text        PRIMARY KEY,
    channel         text        NOT NULL CHECK (channel IN ('sms', 'email')),
    recipient       text        NOT NULL,
    payload_hash    text        NOT NULL,
    outcome         text        NOT NULL CHECK (outcome IN ('accepted', 'rejected')),
    http_status     int         NOT NULL CHECK (http_status IN (200, 400, 422)),
    response_body   jsonb       NOT NULL,
    provider_msg_id text,
    created_at      timestamptz NOT NULL,
    CONSTRAINT idempotency_records_accepted_has_id CHECK (
        (outcome = 'accepted') = (provider_msg_id IS NOT NULL)
    )
);
CREATE INDEX idempotency_records_accepted_idx ON idempotency_records (channel, recipient)
    WHERE outcome = 'accepted';

-- +goose Down
DROP TABLE idempotency_records;
