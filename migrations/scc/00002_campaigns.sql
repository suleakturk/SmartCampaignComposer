-- Campaigns and the LLM call audit log.

-- +goose Up
CREATE TABLE campaigns (
    id                       uuid PRIMARY KEY,
    name                     text   NOT NULL,
    brief                    text   NOT NULL,
    status                   text   NOT NULL CHECK (status IN
        ('draft', 'segment_ready', 'content_ready', 'sending', 'completed', 'cancelled')),
    channels                 text[] NOT NULL
        CHECK (cardinality(channels) >= 1 AND channels <@ ARRAY['sms', 'email']::text[]),

    segment                  jsonb,
    segment_explanation      text,
    segment_version          int NOT NULL DEFAULT 0 CHECK (segment_version >= 0),

    sms_body                 text,
    email_subject            text,
    email_body               text,
    content_version          int NOT NULL DEFAULT 0 CHECK (content_version >= 0),

    approved_at              timestamptz,
    approved_segment_version int,
    approved_content_version int,
    approved_content_hash    text,
    audience_breakdown       jsonb,
    cancelled_at             timestamptz,
    completed_at             timestamptz,
    created_at               timestamptz NOT NULL,
    updated_at               timestamptz NOT NULL,

    -- Approval data is all-or-nothing.
    CONSTRAINT campaigns_approval_complete CHECK (
        (approved_at IS NULL) = (approved_segment_version IS NULL)
        AND (approved_at IS NULL) = (approved_content_version IS NULL)
        AND (approved_at IS NULL) = (approved_content_hash IS NULL)
        AND (approved_at IS NULL) = (audience_breakdown IS NULL)
    ),
    -- Only approved campaigns can be sending, completed or cancelled.
    CONSTRAINT campaigns_status_requires_approval CHECK (
        (status IN ('sending', 'completed', 'cancelled')) = (approved_at IS NOT NULL)
    )
);
CREATE INDEX campaigns_status_idx ON campaigns (status);

-- Once a campaign is approved its definition is frozen: the approved snapshot
-- in deliveries must stay consistent with what the marketer approved.
-- Operational columns (status, completed_at, cancelled_at, updated_at) and the
-- display name stay mutable.
-- +goose StatementBegin
CREATE FUNCTION campaigns_freeze_approved() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.approved_at IS NULL THEN
        RETURN NEW;
    END IF;
    IF NEW.brief IS DISTINCT FROM OLD.brief THEN
        RAISE EXCEPTION 'campaigns column brief is immutable after approval';
    END IF;
    IF NEW.channels IS DISTINCT FROM OLD.channels THEN
        RAISE EXCEPTION 'campaigns column channels is immutable after approval';
    END IF;
    IF NEW.segment IS DISTINCT FROM OLD.segment THEN
        RAISE EXCEPTION 'campaigns column segment is immutable after approval';
    END IF;
    IF NEW.segment_explanation IS DISTINCT FROM OLD.segment_explanation THEN
        RAISE EXCEPTION 'campaigns column segment_explanation is immutable after approval';
    END IF;
    IF NEW.segment_version IS DISTINCT FROM OLD.segment_version THEN
        RAISE EXCEPTION 'campaigns column segment_version is immutable after approval';
    END IF;
    IF NEW.sms_body IS DISTINCT FROM OLD.sms_body THEN
        RAISE EXCEPTION 'campaigns column sms_body is immutable after approval';
    END IF;
    IF NEW.email_subject IS DISTINCT FROM OLD.email_subject THEN
        RAISE EXCEPTION 'campaigns column email_subject is immutable after approval';
    END IF;
    IF NEW.email_body IS DISTINCT FROM OLD.email_body THEN
        RAISE EXCEPTION 'campaigns column email_body is immutable after approval';
    END IF;
    IF NEW.content_version IS DISTINCT FROM OLD.content_version THEN
        RAISE EXCEPTION 'campaigns column content_version is immutable after approval';
    END IF;
    IF NEW.approved_at IS DISTINCT FROM OLD.approved_at THEN
        RAISE EXCEPTION 'campaigns column approved_at is immutable after approval';
    END IF;
    IF NEW.approved_segment_version IS DISTINCT FROM OLD.approved_segment_version THEN
        RAISE EXCEPTION 'campaigns column approved_segment_version is immutable after approval';
    END IF;
    IF NEW.approved_content_version IS DISTINCT FROM OLD.approved_content_version THEN
        RAISE EXCEPTION 'campaigns column approved_content_version is immutable after approval';
    END IF;
    IF NEW.approved_content_hash IS DISTINCT FROM OLD.approved_content_hash THEN
        RAISE EXCEPTION 'campaigns column approved_content_hash is immutable after approval';
    END IF;
    IF NEW.audience_breakdown IS DISTINCT FROM OLD.audience_breakdown THEN
        RAISE EXCEPTION 'campaigns column audience_breakdown is immutable after approval';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER campaigns_freeze_approved
    BEFORE UPDATE ON campaigns
    FOR EACH ROW EXECUTE FUNCTION campaigns_freeze_approved();

CREATE TABLE llm_calls (
    id                uuid PRIMARY KEY,
    campaign_id       uuid REFERENCES campaigns (id),
    kind              text NOT NULL CHECK (kind IN ('segment', 'content')),
    provider          text NOT NULL CHECK (provider IN ('mock', 'anthropic')),
    model             text,
    attempt           int  NOT NULL CHECK (attempt >= 1),
    outcome           text NOT NULL CHECK (outcome IN ('valid', 'invalid', 'error')),
    validation_errors jsonb,
    raw_output        jsonb,
    input_tokens      int,
    output_tokens     int,
    latency_ms        int,
    created_at        timestamptz NOT NULL
);
CREATE INDEX llm_calls_campaign_idx ON llm_calls (campaign_id, created_at);

-- +goose Down
DROP TABLE llm_calls;
DROP TRIGGER campaigns_freeze_approved ON campaigns;
DROP FUNCTION campaigns_freeze_approved();
DROP TABLE campaigns;
