package delivery

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"testing"
	"time"
)

var (
	now      = time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	deadline = now.Add(30 * time.Minute)
	policy   = Policy{MaxAttemptsTotal: 8, MaxErrorAttempts: 5, RetryBase: time.Second, RetryCap: 60 * time.Second, RetryAfterMax: 300 * time.Second, Lease: 30 * time.Second}
)

func full(n time.Duration) time.Duration { return n } // jitter pinned to its maximum
func zero(time.Duration) time.Duration   { return 0 }

func TestDecide(t *testing.T) {
	tests := []struct {
		name      string
		r         Result
		c         Counters // after the attempt
		cancelled bool
		deadline  time.Time
		jitter    func(time.Duration) time.Duration
		status    string
		reason    string
		delay     time.Duration // for retry_scheduled
		clamped   bool
	}{
		{name: "sent", r: Result{Class: ClassSent}, c: Counters{1, 0, 0}, status: StatusSent, reason: ReasonSent},
		{name: "replayed is sent", r: Result{Class: ClassReplayed}, c: Counters{2, 1, 0}, status: StatusSent, reason: ReasonSent},
		{name: "sent wins over cancellation", r: Result{Class: ClassSent}, c: Counters{1, 0, 0}, cancelled: true, status: StatusSent, reason: ReasonSent},
		{name: "permanent", r: Result{Class: ClassPermanent}, c: Counters{1, 0, 0}, status: StatusFailed, reason: ReasonRejected},
		{name: "permanent keeps the real answer when cancelled", r: Result{Class: ClassPermanent}, c: Counters{1, 0, 0}, cancelled: true, status: StatusFailed, reason: ReasonRejected},
		{name: "cancelled + retryable: not processed", r: Result{Class: ClassRetryable}, c: Counters{1, 1, 0}, cancelled: true, status: StatusCancelled, reason: ReasonCampaignCancelled},
		{name: "cancelled + throttled: not processed", r: Result{Class: ClassThrottled}, c: Counters{1, 0, 1}, cancelled: true, status: StatusCancelled, reason: ReasonCampaignCancelled},
		{name: "cancelled + ambiguous: outcome unknown, no retry", r: Result{Class: ClassAmbiguous}, c: Counters{1, 1, 0}, cancelled: true, status: StatusCancelled, reason: ReasonCancelledOutcomeUnknown},
		{name: "8th attempt retryable", r: Result{Class: ClassRetryable}, c: Counters{8, 4, 3}, status: StatusFailed, reason: ReasonAttemptsExhausted},
		{name: "8th attempt throttled", r: Result{Class: ClassThrottled}, c: Counters{8, 0, 8}, status: StatusFailed, reason: ReasonThrottleExhausted},
		{name: "5th error", r: Result{Class: ClassAmbiguous}, c: Counters{5, 5, 0}, status: StatusFailed, reason: ReasonRetriesExhausted},
		{name: "attempt limit checked before error limit", r: Result{Class: ClassRetryable}, c: Counters{8, 5, 0}, status: StatusFailed, reason: ReasonAttemptsExhausted},
		{name: "throttles do not use the error budget", r: Result{Class: ClassThrottled}, c: Counters{7, 0, 7}, jitter: zero, status: StatusRetryScheduled, delay: 0},
		{name: "retryable backoff n=1", r: Result{Class: ClassRetryable}, c: Counters{1, 1, 0}, jitter: full, status: StatusRetryScheduled, delay: time.Second},
		{name: "retryable backoff n=3", r: Result{Class: ClassRetryable}, c: Counters{3, 3, 0}, jitter: full, status: StatusRetryScheduled, delay: 4 * time.Second},
		{name: "backoff capped", r: Result{Class: ClassThrottled}, c: Counters{8 - 1, 0, 7}, jitter: full, status: StatusRetryScheduled, delay: 60 * time.Second},
		{name: "retry-after above backoff wins", r: Result{Class: ClassThrottled, RetryAfter: 90 * time.Second, HasRetryAfter: true}, c: Counters{1, 0, 1}, jitter: full, status: StatusRetryScheduled, delay: 90 * time.Second},
		{name: "backoff above retry-after wins", r: Result{Class: ClassThrottled, RetryAfter: time.Second, HasRetryAfter: true}, c: Counters{4, 0, 4}, jitter: full, status: StatusRetryScheduled, delay: 8 * time.Second},
		{name: "retry-after clamped to 300s", r: Result{Class: ClassThrottled, RetryAfter: time.Hour, HasRetryAfter: true}, c: Counters{1, 0, 1}, jitter: full, status: StatusRetryScheduled, delay: 300 * time.Second, clamped: true},
		{name: "next attempt beyond the deadline", r: Result{Class: ClassRetryable}, c: Counters{1, 1, 0}, jitter: full, deadline: now.Add(500 * time.Millisecond), status: StatusFailed, reason: ReasonRetryDeadlineExceeded},
		{name: "next attempt exactly at the deadline is allowed", r: Result{Class: ClassRetryable}, c: Counters{1, 1, 0}, jitter: full, deadline: now.Add(time.Second), status: StatusRetryScheduled, delay: time.Second},
		{name: "clamped retry beyond the deadline", r: Result{Class: ClassThrottled, RetryAfter: time.Hour, HasRetryAfter: true}, c: Counters{1, 0, 1}, jitter: full, deadline: now.Add(time.Minute), status: StatusFailed, reason: ReasonRetryDeadlineExceeded, clamped: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dl := tt.deadline
			if dl.IsZero() {
				dl = deadline
			}
			j := tt.jitter
			if j == nil {
				j = full
			}
			d := Decide(policy, tt.r, tt.c, tt.cancelled, now, dl, j)
			if d.Status != tt.status || d.FinalReason != tt.reason || d.Clamped != tt.clamped {
				t.Fatalf("got %+v, want status=%s reason=%q clamped=%v", d, tt.status, tt.reason, tt.clamped)
			}
			if tt.status == StatusRetryScheduled && d.NextAttempt.Sub(now) != tt.delay {
				t.Errorf("delay = %v, want %v", d.NextAttempt.Sub(now), tt.delay)
			}
			if tt.status != StatusRetryScheduled && !d.NextAttempt.IsZero() {
				t.Errorf("terminal decision with a next attempt: %+v", d)
			}
		})
	}
}

func TestCountersApply(t *testing.T) {
	c := Counters{Attempts: 3, Errors: 1, Throttles: 1}
	for class, want := range map[Class]Counters{
		ClassSent: {3, 1, 1}, ClassReplayed: {3, 1, 1}, ClassPermanent: {3, 1, 1},
		ClassThrottled: {3, 1, 2}, ClassRetryable: {3, 2, 1}, ClassAmbiguous: {3, 2, 1},
	} {
		if got := c.Apply(class); got != want {
			t.Errorf("%s: %+v, want %+v", class, got, want)
		}
	}
}

func TestBackoffStaysWithinFullJitterBounds(t *testing.T) {
	ceilings := map[int]time.Duration{
		0: time.Second, 1: time.Second, 2: 2 * time.Second, 3: 4 * time.Second, 6: 32 * time.Second,
		7: 60 * time.Second, 40: 60 * time.Second, 63: 60 * time.Second, 64: 60 * time.Second, 1000: 60 * time.Second,
	}
	for n, ceil := range ceilings {
		if got := Backoff(policy, n, full); got != ceil {
			t.Errorf("n=%d: max backoff %v, want %v", n, got, ceil)
		}
		if got := Backoff(policy, n, zero); got != 0 {
			t.Errorf("n=%d: min backoff %v", n, got)
		}
		// A misbehaving jitter source cannot escape the bounds.
		if got := Backoff(policy, n, func(time.Duration) time.Duration { return time.Hour }); got != ceil {
			t.Errorf("n=%d: jitter above the ceiling not clamped: %v", n, got)
		}
		if got := Backoff(policy, n, func(time.Duration) time.Duration { return -time.Hour }); got != 0 {
			t.Errorf("n=%d: negative jitter not clamped: %v", n, got)
		}
	}
}

func TestParseRetryAfter(t *testing.T) {
	tests := []struct {
		in   string
		want time.Duration
		ok   bool
	}{
		{"", 0, false},
		{"0", 0, true},
		{"3", 3 * time.Second, true},
		{" 120 ", 2 * time.Minute, true},
		{"-1", 0, false},
		{"1.5", 0, false},
		{"soon", 0, false},
		{"99999999999", 24 * time.Hour, true},
		{now.Add(90 * time.Second).Format(http.TimeFormat), 90 * time.Second, true},
		{now.Add(-time.Minute).Format(http.TimeFormat), 0, true},
	}
	for _, tt := range tests {
		got, ok := ParseRetryAfter(tt.in, now)
		if got != tt.want || ok != tt.ok {
			t.Errorf("ParseRetryAfter(%q) = %v,%v want %v,%v", tt.in, got, ok, tt.want, tt.ok)
		}
	}
}

func TestClassifyResponse(t *testing.T) {
	replay := http.Header{"Idempotent-Replay": {"true"}}
	retry := http.Header{"Retry-After": {"7"}}
	ok := []byte(`{"status": "accepted", "provider_message_id": "pm_1"}`)
	tests := []struct {
		name   string
		status int
		h      http.Header
		body   []byte
		class  Class
		code   string
	}{
		{"200", 200, nil, ok, ClassSent, ""},
		{"200 replay", 200, replay, ok, ClassReplayed, ""},
		{"200 without id", 200, nil, []byte(`{}`), ClassAmbiguous, "bad_response"},
		{"200 not json", 200, nil, []byte(`<html>`), ClassAmbiguous, "bad_response"},
		{"400", 400, nil, []byte(`{"error":{"code":"INVALID_RECIPIENT","message":"x"}}`), ClassPermanent, "http_400"},
		{"401", 401, nil, nil, ClassPermanent, "http_401"},
		{"403", 403, nil, nil, ClassPermanent, "http_403"},
		{"422", 422, nil, nil, ClassPermanent, "http_422"},
		{"429", 429, retry, nil, ClassThrottled, "http_429"},
		{"500", 500, nil, nil, ClassRetryable, "http_500"},
		{"503", 503, nil, nil, ClassRetryable, "http_503"},
		{"302", 302, nil, nil, ClassRetryable, "http_302"},
	}
	for _, tt := range tests {
		r := ClassifyResponse(tt.status, tt.h, tt.body, now)
		if r.Class != tt.class || r.ErrorCode != tt.code || r.HTTPStatus != tt.status {
			t.Errorf("%s: %+v", tt.name, r)
		}
	}
	if r := ClassifyResponse(200, nil, ok, now); r.ProviderMessageID != "pm_1" {
		t.Errorf("id: %+v", r)
	}
	if r := ClassifyResponse(429, retry, nil, now); !r.HasRetryAfter || r.RetryAfter != 7*time.Second {
		t.Errorf("retry-after: %+v", r)
	}
	if r := ClassifyResponse(400, nil, []byte(`{"error":{"code":"INVALID_RECIPIENT","message":"bad"}}`), now); r.Error != "INVALID_RECIPIENT: bad" {
		t.Errorf("error text: %q", r.Error)
	}
}

func TestClassifyError(t *testing.T) {
	dial := &url.Error{Op: "Post", URL: "http://x", Err: &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}}
	dialTimeout := &url.Error{Op: "Post", URL: "http://x", Err: &net.OpError{Op: "dial", Net: "tcp", Err: context.DeadlineExceeded}}
	readReset := &url.Error{Op: "Post", URL: "http://x", Err: &net.OpError{Op: "read", Net: "tcp", Err: errors.New("connection reset by peer")}}
	timeout := &url.Error{Op: "Post", URL: "http://x", Err: context.DeadlineExceeded}
	eof := fmt.Errorf("wrapped: %w", &url.Error{Op: "Post", URL: "http://x", Err: errors.New("EOF")})

	for name, tc := range map[string]struct {
		err   error
		class Class
		code  string
	}{
		"connection refused":       {dial, ClassRetryable, "connect_error"},
		"dial timeout: never sent": {dialTimeout, ClassRetryable, "connect_error"},
		"timeout after sending":    {timeout, ClassAmbiguous, "timeout"},
		"reset while reading":      {readReset, ClassAmbiguous, "connection_lost"},
		"eof":                      {eof, ClassAmbiguous, "connection_lost"},
	} {
		r := ClassifyError(tc.err)
		if r.Class != tc.class || r.ErrorCode != tc.code || r.Error == "" {
			t.Errorf("%s: %+v", name, r)
		}
	}
}
