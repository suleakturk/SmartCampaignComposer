// Package delivery holds the delivery queue: claiming, the pre-send and
// result transactions, the retry policy, error classification, the deadline
// sweeper, campaign completion and campaign cancellation
// (docs/ARCHITECTURE.md §7).
package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"smartcampaigncomposer/internal/config"
)

// Class is the classification of one send attempt. The values are the
// outcome values of delivery_attempts.
type Class string

// Attempt classes (ARCHITECTURE §7.7).
const (
	ClassSent      Class = "sent"
	ClassReplayed  Class = "replayed"
	ClassPermanent Class = "permanent"
	ClassThrottled Class = "throttled"
	ClassRetryable Class = "retryable"
	ClassAmbiguous Class = "ambiguous"
)

// Delivery statuses and final reasons, as the deliveries CHECKs spell them.
const (
	StatusPending        = "pending"
	StatusLeased         = "leased"
	StatusInFlight       = "in_flight"
	StatusRetryScheduled = "retry_scheduled"
	StatusSent           = "sent"
	StatusFailed         = "failed"
	StatusSkipped        = "skipped"
	StatusCancelled      = "cancelled"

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

// Policy holds the retry limits (config.Worker).
type Policy struct {
	MaxAttemptsTotal int
	MaxErrorAttempts int
	RetryBase        time.Duration
	RetryCap         time.Duration
	RetryAfterMax    time.Duration
	Lease            time.Duration
}

// PolicyFromConfig extracts the policy from the worker configuration.
func PolicyFromConfig(c config.Worker) Policy {
	return Policy{
		MaxAttemptsTotal: c.MaxAttemptsTotal,
		MaxErrorAttempts: c.MaxErrorAttempts,
		RetryBase:        c.RetryBase,
		RetryCap:         c.RetryCap,
		RetryAfterMax:    c.RetryAfterMax,
		Lease:            c.LeaseDuration,
	}
}

// Result is what one HTTP attempt produced.
type Result struct {
	Class             Class
	HTTPStatus        int // 0 when no response arrived
	ProviderMessageID string
	// RetryAfter is the parsed Retry-After of a 429; HasRetryAfter tells
	// whether a valid one was present.
	RetryAfter    time.Duration
	HasRetryAfter bool
	ErrorCode     string // e.g. http_503, timeout, connect_error
	Error         string
	Latency       time.Duration
}

// Counters are the delivery counters after the attempt has been applied.
type Counters struct {
	Attempts, Errors, Throttles int
}

// Apply returns the counters after an attempt of class c. attempt_count was
// already incremented by the pre-send transaction.
func (c Counters) Apply(class Class) Counters {
	switch class {
	case ClassThrottled:
		c.Throttles++
	case ClassRetryable, ClassAmbiguous:
		c.Errors++
	}
	return c
}

// Decision is the outcome of the retry decision.
type Decision struct {
	Status      string
	FinalReason string // empty for retry_scheduled
	NextAttempt time.Time
	// Clamped reports that a Retry-After above RetryAfterMax was cut down.
	Clamped bool
}

// Decide applies the retry decision of ARCHITECTURE §7.7 to the result of an
// attempt, in order:
//
//  1. sent or replayed → sent
//  2. permanent → failed / rejected (the provider's real answer is kept even
//     for a cancelled campaign)
//  3. campaign cancelled → cancelled: campaign_cancelled when the provider
//     did not process the request (429, 5xx, no connection), and
//     cancelled_outcome_unknown when it may have (timeout, lost connection).
//     No retry in either case.
//  4. attempts ≥ MaxAttemptsTotal → failed / attempts_exhausted
//     (throttle_exhausted when this attempt was a 429)
//  5. errors ≥ MaxErrorAttempts → failed / retries_exhausted
//  6. next attempt after the deadline → failed / retry_deadline_exceeded
//  7. otherwise retry_scheduled at now + delay
//
// c must already include this attempt (Counters.Apply). jitter returns a
// uniformly random duration in [0, n]; it is injected so tests can pin it.
func Decide(p Policy, r Result, c Counters, campaignCancelled bool, now, deadline time.Time, jitter func(n time.Duration) time.Duration) Decision {
	switch {
	case r.Class == ClassSent || r.Class == ClassReplayed:
		return Decision{Status: StatusSent, FinalReason: ReasonSent}
	case r.Class == ClassPermanent:
		return Decision{Status: StatusFailed, FinalReason: ReasonRejected}
	case campaignCancelled && r.Class == ClassAmbiguous:
		return Decision{Status: StatusCancelled, FinalReason: ReasonCancelledOutcomeUnknown}
	case campaignCancelled:
		return Decision{Status: StatusCancelled, FinalReason: ReasonCampaignCancelled}
	case c.Attempts >= p.MaxAttemptsTotal:
		if r.Class == ClassThrottled {
			return Decision{Status: StatusFailed, FinalReason: ReasonThrottleExhausted}
		}
		return Decision{Status: StatusFailed, FinalReason: ReasonAttemptsExhausted}
	case c.Errors >= p.MaxErrorAttempts:
		return Decision{Status: StatusFailed, FinalReason: ReasonRetriesExhausted}
	}

	var delay time.Duration
	clamped := false
	if r.Class == ClassThrottled {
		delay = Backoff(p, c.Throttles, jitter)
		if r.HasRetryAfter && r.RetryAfter > delay {
			delay = r.RetryAfter
		}
		if delay > p.RetryAfterMax {
			delay, clamped = p.RetryAfterMax, true
		}
	} else {
		delay = Backoff(p, c.Errors, jitter)
	}
	next := now.Add(delay)
	if next.After(deadline) {
		return Decision{Status: StatusFailed, FinalReason: ReasonRetryDeadlineExceeded, Clamped: clamped}
	}
	return Decision{Status: StatusRetryScheduled, NextAttempt: next, Clamped: clamped}
}

// Backoff is full-jitter exponential backoff: a random duration in
// [0, min(RetryCap, RetryBase·2^(n-1))] for the n-th failure (n ≥ 1).
func Backoff(p Policy, n int, jitter func(time.Duration) time.Duration) time.Duration {
	if n < 1 {
		n = 1
	}
	ceiling := p.RetryCap
	if n-1 < 62 {
		if d := p.RetryBase << (n - 1); d > 0 && d < ceiling {
			ceiling = d
		}
	}
	d := jitter(ceiling)
	return min(max(d, 0), ceiling)
}

// ParseRetryAfter reads a Retry-After header: delay-seconds or an HTTP-date.
// It reports false for a missing or invalid value; a date in the past is 0.
func ParseRetryAfter(v string, now time.Time) (time.Duration, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, false
	}
	if secs, err := strconv.ParseInt(v, 10, 64); err == nil {
		if secs < 0 {
			return 0, false
		}
		if secs > int64(24*time.Hour/time.Second) {
			secs = int64(24 * time.Hour / time.Second) // far above RetryAfterMax anyway
		}
		return time.Duration(secs) * time.Second, true
	}
	if t, err := http.ParseTime(v); err == nil {
		return max(t.Sub(now), 0), true
	}
	return 0, false
}

// ClassifyResponse classifies an HTTP response (ARCHITECTURE §7.7).
func ClassifyResponse(status int, header http.Header, body []byte, now time.Time) Result {
	r := Result{HTTPStatus: status, ErrorCode: "http_" + strconv.Itoa(status)}
	switch {
	case status >= 200 && status < 300:
		var parsed struct {
			ProviderMessageID string `json:"provider_message_id"`
		}
		if err := json.Unmarshal(body, &parsed); err != nil || parsed.ProviderMessageID == "" {
			// The provider may have accepted, but we cannot record it as sent
			// without its id. Retrying with the same key gets a replay.
			r.Class, r.ErrorCode, r.Error = ClassAmbiguous, "bad_response", "2xx response without provider_message_id"
			return r
		}
		r.ProviderMessageID, r.ErrorCode = parsed.ProviderMessageID, ""
		r.Class = ClassSent
		if header.Get("Idempotent-Replay") == "true" {
			r.Class = ClassReplayed
		}
	case status == http.StatusTooManyRequests:
		r.Class = ClassThrottled
		r.RetryAfter, r.HasRetryAfter = ParseRetryAfter(header.Get("Retry-After"), now)
	case status >= 500:
		r.Class = ClassRetryable
	case status >= 400:
		// 400 and 422 are rejections; 401, 403 and other 4xx are permanent too
		// (misconfiguration, logged with the status).
		r.Class = ClassPermanent
	default:
		r.Class = ClassRetryable
	}
	if r.Class != ClassSent && r.Class != ClassReplayed {
		r.Error = errorMessage(body)
	}
	return r
}

func errorMessage(body []byte) string {
	var e struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	if json.Unmarshal(body, &e) == nil && e.Error.Code != "" {
		return e.Error.Code + ": " + e.Error.Message
	}
	if len(body) > 200 {
		body = body[:200]
	}
	return string(body)
}

// ClassifyError classifies a request that got no HTTP response. A failure to
// connect (dial: refused, DNS, dial timeout) means the request never left, so
// it is retryable. Anything after that (timeout, reset, EOF) is ambiguous:
// the provider may have processed it.
func ClassifyError(err error) Result {
	r := Result{Error: err.Error()}
	var opErr *net.OpError
	switch {
	case errors.As(err, &opErr) && opErr.Op == "dial":
		r.Class, r.ErrorCode = ClassRetryable, "connect_error"
	case errors.Is(err, context.DeadlineExceeded) || isTimeout(err):
		r.Class, r.ErrorCode = ClassAmbiguous, "timeout"
	default:
		r.Class, r.ErrorCode = ClassAmbiguous, "connection_lost"
	}
	return r
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}
