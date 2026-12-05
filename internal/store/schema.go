package store

// DeliveryPayloadColumns are the approved snapshot columns of deliveries.
// They are written once by the approval transaction and protected by the
// deliveries_protect_snapshot trigger (migrations/scc/00003_deliveries.sql).
var DeliveryPayloadColumns = []string{
	"id",
	"campaign_id",
	"user_id",
	"channel",
	"recipient",
	"subject",
	"body",
	"sms_encoding",
	"sms_units",
	"personalization",
	"payload_hash",
	"deadline_at",
	"created_at",
}

// DeliveryOperationalColumns are updated by the worker during normal delivery
// and must never be blocked by the snapshot trigger.
var DeliveryOperationalColumns = []string{
	"status",
	"attempt_count",
	"error_count",
	"throttle_count",
	"next_attempt_at",
	"locked_by",
	"locked_until",
	"lease_token",
	"provider_message_id",
	"final_reason",
	"last_error_code",
	"last_error",
	"sent_at",
	"updated_at",
}

// Delivery statuses.
const (
	DeliveryPending        = "pending"
	DeliveryLeased         = "leased"
	DeliveryInFlight       = "in_flight"
	DeliveryRetryScheduled = "retry_scheduled"
	DeliverySent           = "sent"
	DeliveryFailed         = "failed"
	DeliverySkipped        = "skipped"
	DeliveryCancelled      = "cancelled"
)

// Final reasons recorded on terminal deliveries. Each one is valid only with
// the status the deliveries_final_reason_matches_status CHECK allows.
const (
	ReasonSent                    = "sent"
	ReasonRejected                = "rejected"
	ReasonConsentRevoked          = "consent_revoked"
	ReasonCampaignCancelled       = "campaign_cancelled"
	ReasonCancelledOutcomeUnknown = "cancelled_outcome_unknown"
	ReasonAttemptsExhausted       = "attempts_exhausted"
	ReasonThrottleExhausted       = "throttle_exhausted"
	ReasonRetriesExhausted        = "retries_exhausted"
	ReasonRetryDeadlineExceeded   = "retry_deadline_exceeded"
)
