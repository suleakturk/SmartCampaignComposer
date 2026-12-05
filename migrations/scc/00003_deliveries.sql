-- Deliveries are both the approved per-recipient snapshot and the send queue.
-- See docs/ARCHITECTURE.md §4.4–4.5 and §7.

-- +goose Up
CREATE TABLE deliveries (
    -- Snapshot (payload): written once by the approval transaction, never changed.
    id                  uuid        PRIMARY KEY,          -- also the provider Idempotency-Key
    campaign_id         uuid        NOT NULL REFERENCES campaigns (id) ON DELETE RESTRICT,
    user_id             bigint      NOT NULL REFERENCES users (id)     ON DELETE RESTRICT,
    channel             text        NOT NULL CHECK (channel IN ('sms', 'email')),
    recipient           text        NOT NULL CHECK (recipient <> ''),
    subject             text,
    body                text        NOT NULL CHECK (body <> ''),
    sms_encoding        text,
    sms_units           int,
    personalization     jsonb       NOT NULL,
    payload_hash        text        NOT NULL CHECK (payload_hash ~ '^[0-9a-f]{64}$'),
    deadline_at         timestamptz NOT NULL,
    created_at          timestamptz NOT NULL,

    -- Operational state: updated by the worker.
    status              text        NOT NULL CHECK (status IN
        ('pending', 'leased', 'in_flight', 'retry_scheduled', 'sent', 'failed', 'skipped', 'cancelled')),
    attempt_count       int         NOT NULL DEFAULT 0,   -- started send attempts (incl. 429)
    error_count         int         NOT NULL DEFAULT 0,   -- non-429 failed or ambiguous attempts
    throttle_count      int         NOT NULL DEFAULT 0,   -- 429 responses
    next_attempt_at     timestamptz NOT NULL,
    locked_by           text,
    locked_until        timestamptz,
    lease_token         uuid,
    provider_message_id text,
    final_reason        text,
    last_error_code     text,
    last_error          text,
    sent_at             timestamptz,
    updated_at          timestamptz NOT NULL,

    CONSTRAINT deliveries_one_per_recipient_channel UNIQUE (campaign_id, user_id, channel),

    -- Channel-specific payload shape. SMS must fit one segment:
    -- GSM-7 up to 160 units, UCS-2 up to 70 units.
    -- coalesce(..., false): a CHECK passes when its expression is NULL, so a
    -- NULL encoding or unit count must evaluate to false explicitly.
    CONSTRAINT deliveries_sms_payload CHECK (
        channel <> 'sms' OR coalesce(
            subject IS NULL
            AND ((sms_encoding = 'GSM7' AND sms_units BETWEEN 1 AND 160)
              OR (sms_encoding = 'UCS2' AND sms_units BETWEEN 1 AND 70)),
            false)
    ),
    CONSTRAINT deliveries_email_payload CHECK (
        channel <> 'email' OR (
            subject IS NOT NULL AND subject <> ''
            AND char_length(subject) <= 80
            AND sms_encoding IS NULL AND sms_units IS NULL
        )
    ),

    -- Attempt budget. 8 mirrors MAX_ATTEMPTS_TOTAL; every 429 and every
    -- error/ambiguous outcome belongs to exactly one started attempt.
    CONSTRAINT deliveries_attempt_limit CHECK (attempt_count BETWEEN 0 AND 8),
    CONSTRAINT deliveries_counters_consistent CHECK (
        error_count >= 0 AND throttle_count >= 0
        AND error_count + throttle_count <= attempt_count
    ),

    -- Terminal statuses carry a reason that belongs to that status; others carry none.
    CONSTRAINT deliveries_final_reason_matches_status CHECK (
        coalesce(CASE status
            WHEN 'sent'      THEN final_reason = 'sent'
            WHEN 'skipped'   THEN final_reason = 'consent_revoked'
            WHEN 'cancelled' THEN final_reason IN ('campaign_cancelled', 'cancelled_outcome_unknown')
            WHEN 'failed'    THEN final_reason IN ('rejected', 'attempts_exhausted', 'throttle_exhausted',
                                                   'retries_exhausted', 'retry_deadline_exceeded')
            ELSE final_reason IS NULL
        END, false)
    ),
    CONSTRAINT deliveries_sent_has_provider_ack CHECK (
        status <> 'sent' OR (sent_at IS NOT NULL AND provider_message_id IS NOT NULL)
    ),
    CONSTRAINT deliveries_lease_fields CHECK (
        status NOT IN ('leased', 'in_flight')
        OR (lease_token IS NOT NULL AND locked_by IS NOT NULL AND locked_until IS NOT NULL)
    )
);

CREATE INDEX deliveries_claim_idx ON deliveries (channel, next_attempt_at)
    WHERE status IN ('pending', 'retry_scheduled', 'leased', 'in_flight');
CREATE INDEX deliveries_campaign_status_idx ON deliveries (campaign_id, status);
CREATE INDEX deliveries_deadline_idx ON deliveries (deadline_at)
    WHERE status IN ('pending', 'retry_scheduled', 'leased');

-- Snapshot immutability (ARCHITECTURE §4.5). Only the payload columns listed
-- here are protected; operational columns stay freely updatable. The list is
-- mirrored in internal/store/schema.go and checked by snapshot_trigger_test.go.
-- +goose StatementBegin
CREATE FUNCTION deliveries_protect_snapshot() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.id IS DISTINCT FROM OLD.id THEN
        RAISE EXCEPTION 'deliveries snapshot column id is immutable';
    END IF;
    IF NEW.campaign_id IS DISTINCT FROM OLD.campaign_id THEN
        RAISE EXCEPTION 'deliveries snapshot column campaign_id is immutable';
    END IF;
    IF NEW.user_id IS DISTINCT FROM OLD.user_id THEN
        RAISE EXCEPTION 'deliveries snapshot column user_id is immutable';
    END IF;
    IF NEW.channel IS DISTINCT FROM OLD.channel THEN
        RAISE EXCEPTION 'deliveries snapshot column channel is immutable';
    END IF;
    IF NEW.recipient IS DISTINCT FROM OLD.recipient THEN
        RAISE EXCEPTION 'deliveries snapshot column recipient is immutable';
    END IF;
    IF NEW.subject IS DISTINCT FROM OLD.subject THEN
        RAISE EXCEPTION 'deliveries snapshot column subject is immutable';
    END IF;
    IF NEW.body IS DISTINCT FROM OLD.body THEN
        RAISE EXCEPTION 'deliveries snapshot column body is immutable';
    END IF;
    IF NEW.sms_encoding IS DISTINCT FROM OLD.sms_encoding THEN
        RAISE EXCEPTION 'deliveries snapshot column sms_encoding is immutable';
    END IF;
    IF NEW.sms_units IS DISTINCT FROM OLD.sms_units THEN
        RAISE EXCEPTION 'deliveries snapshot column sms_units is immutable';
    END IF;
    IF NEW.personalization IS DISTINCT FROM OLD.personalization THEN
        RAISE EXCEPTION 'deliveries snapshot column personalization is immutable';
    END IF;
    IF NEW.payload_hash IS DISTINCT FROM OLD.payload_hash THEN
        RAISE EXCEPTION 'deliveries snapshot column payload_hash is immutable';
    END IF;
    IF NEW.deadline_at IS DISTINCT FROM OLD.deadline_at THEN
        RAISE EXCEPTION 'deliveries snapshot column deadline_at is immutable';
    END IF;
    IF NEW.created_at IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION 'deliveries snapshot column created_at is immutable';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER deliveries_protect_snapshot
    BEFORE UPDATE ON deliveries
    FOR EACH ROW EXECUTE FUNCTION deliveries_protect_snapshot();

-- Deliveries are an audit trail of what was approved and sent: row deletes are
-- refused. (Test fixtures reset the schema with TRUNCATE, which does not fire
-- row-level triggers.)
-- +goose StatementBegin
CREATE FUNCTION deliveries_forbid_delete() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'deliveries rows cannot be deleted';
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER deliveries_forbid_delete
    BEFORE DELETE ON deliveries
    FOR EACH ROW EXECUTE FUNCTION deliveries_forbid_delete();

CREATE TABLE delivery_attempts (
    id          bigserial PRIMARY KEY,
    delivery_id uuid        NOT NULL REFERENCES deliveries (id),
    attempt_no  int         NOT NULL CHECK (attempt_no BETWEEN 1 AND 8),
    lease_token uuid        NOT NULL,
    started_at  timestamptz NOT NULL,
    finished_at timestamptz,
    outcome     text CHECK (outcome IS NULL OR outcome IN
        ('sent', 'replayed', 'permanent', 'throttled', 'retryable', 'ambiguous', 'lease_expired')),
    http_status int,
    error       text,
    latency_ms  int,
    CONSTRAINT delivery_attempts_unique_no UNIQUE (delivery_id, attempt_no)
);

-- +goose Down
DROP TABLE delivery_attempts;
DROP TRIGGER deliveries_forbid_delete ON deliveries;
DROP FUNCTION deliveries_forbid_delete();
DROP TRIGGER deliveries_protect_snapshot ON deliveries;
DROP FUNCTION deliveries_protect_snapshot();
DROP TABLE deliveries;
