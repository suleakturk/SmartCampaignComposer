// Package config loads and validates service configuration from the environment.
//
// Every loader collects all problems and returns them together, so a
// misconfigured deployment fails fast with one complete error message
// instead of failing on the first missing variable.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"strconv"
	"strings"
	"time"
)

// Hard limits that other layers rely on. HardMaxAttemptsTotal mirrors the
// CHECK (attempt_count <= 8) constraint on the deliveries table, and
// MaxRatePerChannel is the case requirement of 100 messages/second/channel.
const (
	HardMaxAttemptsTotal = 8
	MaxRatePerChannel    = 100
)

// LookupFunc matches os.LookupEnv so tests can inject an environment.
type LookupFunc func(key string) (string, bool)

// FromEnv reads from the process environment.
var FromEnv LookupFunc = os.LookupEnv

// LLMProvider selects the LLM implementation. There is no implicit fallback:
// the value must be set explicitly.
type LLMProvider string

const (
	LLMProviderMock      LLMProvider = "mock"
	LLMProviderAnthropic LLMProvider = "anthropic"
)

// LLM configures the LLM client used by the API.
type LLM struct {
	Provider          LLMProvider
	APIKey            string
	Model             string
	Timeout           time.Duration
	MaxRepairAttempts int
}

// LogValue keeps the API key out of logs.
func (l LLM) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("provider", string(l.Provider)),
		slog.String("model", l.Model),
		slog.Duration("timeout", l.Timeout),
		slog.Int("max_repair_attempts", l.MaxRepairAttempts),
		slog.Bool("api_key_set", l.APIKey != ""),
	)
}

// API is the configuration of cmd/api.
type API struct {
	HTTPAddr    string
	DatabaseURL string
	LLM         LLM
	// DeliveryDeadline is how long after approval a delivery may still be
	// attempted; the approval transaction writes deadline_at from it. The
	// worker reads the same variable for its retry policy.
	DeliveryDeadline time.Duration
}

// Worker is the configuration of cmd/worker.
type Worker struct {
	HTTPAddr        string
	DatabaseURL     string
	ProviderBaseURL string

	RateLimitPerChannel int
	DispatchConcurrency int
	ClaimBatch          int
	SendTimeout         time.Duration
	LeaseDuration       time.Duration

	MaxAttemptsTotal int
	MaxErrorAttempts int
	RetryBase        time.Duration
	RetryCap         time.Duration
	RetryAfterMax    time.Duration
	DeliveryDeadline time.Duration

	LockHeartbeatInterval time.Duration
	LockHeartbeatTimeout  time.Duration
}

// MockProvider is the configuration of cmd/mockprovider.
//
// The four chaos rates are mutually exclusive outcomes of one draw per
// request, so their sum may not exceed 1. They apply only to requests that
// would create a new record; replays are never disturbed.
type MockProvider struct {
	HTTPAddr    string
	DatabaseURL string
	// Admin enables /admin/*. Without it those paths answer 404.
	Admin bool

	// RateLimit is the sliding-window limit (requests per second, per channel).
	RateLimit int
	// RetryAfter is the Retry-After value sent with 429 (whole seconds, rounded up).
	RetryAfter time.Duration

	ChaosSeed                int64
	Chaos5xxRate             float64
	Chaos429Rate             float64
	ChaosPermanentRate       float64
	ChaosDropAfterAcceptRate float64
	LatencyMin               time.Duration
	LatencyMax               time.Duration
}

// LoadAPI reads and validates the API configuration.
func LoadAPI(lookup LookupFunc) (API, error) {
	r := reader{lookup: lookup}
	cfg := API{
		HTTPAddr:    r.str("API_HTTP_ADDR", ":8080"),
		DatabaseURL: r.required("DATABASE_URL"),
		LLM:         r.llm(),

		DeliveryDeadline: r.duration("DELIVERY_DEADLINE", 30*time.Minute),
	}
	r.check(cfg.DeliveryDeadline > 0, "DELIVERY_DEADLINE", "must be positive")
	return cfg, r.err()
}

// LoadWorker reads and validates the worker configuration.
func LoadWorker(lookup LookupFunc) (Worker, error) {
	r := reader{lookup: lookup}
	cfg := Worker{
		HTTPAddr:        r.str("WORKER_HTTP_ADDR", ":8081"),
		DatabaseURL:     r.required("DATABASE_URL"),
		ProviderBaseURL: r.str("PROVIDER_BASE_URL", "http://mock-provider:8090"),

		RateLimitPerChannel: r.int("RATE_LIMIT_PER_CHANNEL", MaxRatePerChannel),
		DispatchConcurrency: r.int("DISPATCH_CONCURRENCY", 32),
		ClaimBatch:          r.int("CLAIM_BATCH", 50),
		SendTimeout:         r.duration("SEND_TIMEOUT", 5*time.Second),
		LeaseDuration:       r.duration("LEASE_DURATION", 30*time.Second),

		MaxAttemptsTotal: r.int("MAX_ATTEMPTS_TOTAL", HardMaxAttemptsTotal),
		MaxErrorAttempts: r.int("MAX_ERROR_ATTEMPTS", 5),
		RetryBase:        r.duration("RETRY_BASE", time.Second),
		RetryCap:         r.duration("RETRY_CAP", 60*time.Second),
		RetryAfterMax:    r.duration("RETRY_AFTER_MAX", 300*time.Second),
		DeliveryDeadline: r.duration("DELIVERY_DEADLINE", 30*time.Minute),

		LockHeartbeatInterval: r.duration("LOCK_HEARTBEAT_INTERVAL", 2*time.Second),
		LockHeartbeatTimeout:  r.duration("LOCK_HEARTBEAT_TIMEOUT", time.Second),
	}

	r.check(cfg.RateLimitPerChannel >= 1 && cfg.RateLimitPerChannel <= MaxRatePerChannel,
		"RATE_LIMIT_PER_CHANNEL", fmt.Sprintf("must be between 1 and %d", MaxRatePerChannel))
	r.check(cfg.DispatchConcurrency >= 1, "DISPATCH_CONCURRENCY", "must be at least 1")
	r.check(cfg.ClaimBatch >= 1, "CLAIM_BATCH", "must be at least 1")
	r.check(cfg.SendTimeout > 0, "SEND_TIMEOUT", "must be positive")
	r.check(cfg.LeaseDuration > cfg.SendTimeout, "LEASE_DURATION", "must be greater than SEND_TIMEOUT")
	r.check(cfg.MaxAttemptsTotal >= 1 && cfg.MaxAttemptsTotal <= HardMaxAttemptsTotal,
		"MAX_ATTEMPTS_TOTAL", fmt.Sprintf("must be between 1 and %d (database CHECK limit)", HardMaxAttemptsTotal))
	r.check(cfg.MaxErrorAttempts >= 1 && cfg.MaxErrorAttempts <= cfg.MaxAttemptsTotal,
		"MAX_ERROR_ATTEMPTS", "must be between 1 and MAX_ATTEMPTS_TOTAL")
	r.check(cfg.RetryBase > 0, "RETRY_BASE", "must be positive")
	r.check(cfg.RetryCap >= cfg.RetryBase, "RETRY_CAP", "must be greater than or equal to RETRY_BASE")
	r.check(cfg.RetryAfterMax > 0, "RETRY_AFTER_MAX", "must be positive")
	r.check(cfg.DeliveryDeadline > 0, "DELIVERY_DEADLINE", "must be positive")
	r.check(cfg.LockHeartbeatInterval > 0, "LOCK_HEARTBEAT_INTERVAL", "must be positive")
	r.check(cfg.LockHeartbeatTimeout > 0 && cfg.LockHeartbeatTimeout < cfg.LockHeartbeatInterval,
		"LOCK_HEARTBEAT_TIMEOUT", "must be positive and less than LOCK_HEARTBEAT_INTERVAL")

	return cfg, r.err()
}

// LoadMockProvider reads and validates the mock provider configuration.
func LoadMockProvider(lookup LookupFunc) (MockProvider, error) {
	r := reader{lookup: lookup}
	cfg := MockProvider{
		HTTPAddr:    r.str("PROVIDER_HTTP_ADDR", ":8090"),
		DatabaseURL: r.required("PROVIDER_DATABASE_URL"),
		Admin:       r.bool("PROVIDER_ADMIN", false),

		RateLimit:  r.int("PROVIDER_RATE_LIMIT", MaxRatePerChannel),
		RetryAfter: r.duration("PROVIDER_RETRY_AFTER", time.Second),

		ChaosSeed:                r.int64("CHAOS_SEED", 1),
		Chaos5xxRate:             r.rate("CHAOS_5XX_RATE"),
		Chaos429Rate:             r.rate("CHAOS_429_RATE"),
		ChaosPermanentRate:       r.rate("CHAOS_PERMANENT_RATE"),
		ChaosDropAfterAcceptRate: r.rate("CHAOS_DROP_AFTER_ACCEPT_RATE"),
		LatencyMin:               r.duration("LATENCY_MIN", 0),
		LatencyMax:               r.duration("LATENCY_MAX", 0),
	}

	r.check(cfg.RateLimit >= 1, "PROVIDER_RATE_LIMIT", "must be at least 1")
	r.check(cfg.RetryAfter >= time.Second, "PROVIDER_RETRY_AFTER", "must be at least 1s (the header carries whole seconds)")
	r.check(cfg.LatencyMin >= 0, "LATENCY_MIN", "must not be negative")
	r.check(cfg.LatencyMax >= cfg.LatencyMin, "LATENCY_MAX", "must be greater than or equal to LATENCY_MIN")
	sum := cfg.Chaos5xxRate + cfg.Chaos429Rate + cfg.ChaosPermanentRate + cfg.ChaosDropAfterAcceptRate
	r.check(sum <= 1, "CHAOS_*_RATE", fmt.Sprintf("rates are exclusive outcomes and must sum to at most 1, got %g", sum))
	return cfg, r.err()
}

// reader accumulates validation errors while reading variables.
type reader struct {
	lookup LookupFunc
	errs   []error
}

func (r *reader) addf(key, format string, args ...any) {
	r.errs = append(r.errs, fmt.Errorf("%s: %s", key, fmt.Sprintf(format, args...)))
}

func (r *reader) check(ok bool, key, msg string) {
	if !ok {
		r.addf(key, "%s", msg)
	}
}

func (r *reader) err() error {
	return errors.Join(r.errs...)
}

// raw returns the trimmed value and whether it is set to a non-empty value.
func (r *reader) raw(key string) (string, bool) {
	v, ok := r.lookup(key)
	v = strings.TrimSpace(v)
	return v, ok && v != ""
}

func (r *reader) str(key, def string) string {
	if v, ok := r.raw(key); ok {
		return v
	}
	return def
}

func (r *reader) required(key string) string {
	v, ok := r.raw(key)
	if !ok {
		r.addf(key, "is required")
	}
	return v
}

func (r *reader) int(key string, def int) int {
	v, ok := r.raw(key)
	if !ok {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		r.addf(key, "must be an integer, got %q", v)
		return def
	}
	return n
}

func (r *reader) int64(key string, def int64) int64 {
	v, ok := r.raw(key)
	if !ok {
		return def
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		r.addf(key, "must be an integer, got %q", v)
		return def
	}
	return n
}

func (r *reader) bool(key string, def bool) bool {
	v, ok := r.raw(key)
	if !ok {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		r.addf(key, "must be true or false, got %q", v)
		return def
	}
	return b
}

// rate reads a probability in [0, 1]; the default is 0 (chaos off).
func (r *reader) rate(key string) float64 {
	v, ok := r.raw(key)
	if !ok {
		return 0
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || math.IsNaN(f) || f < 0 || f > 1 {
		r.addf(key, "must be a number between 0 and 1, got %q", v)
		return 0
	}
	return f
}

func (r *reader) duration(key string, def time.Duration) time.Duration {
	v, ok := r.raw(key)
	if !ok {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		r.addf(key, "must be a Go duration such as 5s or 2m, got %q", v)
		return def
	}
	return d
}

func (r *reader) llm() LLM {
	cfg := LLM{
		Provider:          LLMProvider(r.str("LLM_PROVIDER", "")),
		APIKey:            r.str("ANTHROPIC_API_KEY", ""),
		Model:             r.str("LLM_MODEL", "claude-sonnet-5-5"),
		Timeout:           r.duration("LLM_TIMEOUT", 60*time.Second),
		MaxRepairAttempts: r.int("LLM_MAX_REPAIR_ATTEMPTS", 2),
	}

	switch cfg.Provider {
	case "":
		r.addf("LLM_PROVIDER", "is required; set it to %q or %q", LLMProviderMock, LLMProviderAnthropic)
	case LLMProviderMock:
	case LLMProviderAnthropic:
		if cfg.APIKey == "" {
			r.addf("ANTHROPIC_API_KEY", "is required when LLM_PROVIDER=%s (no automatic fallback to mock)", LLMProviderAnthropic)
		}
	default:
		r.addf("LLM_PROVIDER", "must be %q or %q, got %q", LLMProviderMock, LLMProviderAnthropic, cfg.Provider)
	}

	r.check(cfg.Timeout > 0, "LLM_TIMEOUT", "must be positive")
	r.check(cfg.MaxRepairAttempts >= 0, "LLM_MAX_REPAIR_ATTEMPTS", "must not be negative")
	return cfg
}
