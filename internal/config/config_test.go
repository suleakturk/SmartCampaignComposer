package config

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func env(kv map[string]string) LookupFunc {
	return func(key string) (string, bool) {
		v, ok := kv[key]
		return v, ok
	}
}

func merge(base map[string]string, overrides map[string]string) map[string]string {
	out := make(map[string]string, len(base)+len(overrides))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range overrides {
		out[k] = v
	}
	return out
}

var validAPIEnv = map[string]string{
	"DATABASE_URL": "postgres://scc:scc@localhost:5432/scc",
	"LLM_PROVIDER": "mock",
}

func TestLoadAPI_MockDefaults(t *testing.T) {
	cfg, err := LoadAPI(env(validAPIEnv))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.LLM.Provider != LLMProviderMock {
		t.Errorf("provider = %q, want mock", cfg.LLM.Provider)
	}
	if cfg.HTTPAddr != ":8080" {
		t.Errorf("addr = %q, want :8080", cfg.HTTPAddr)
	}
	if cfg.LLM.Model != "claude-sonnet-5-5" {
		t.Errorf("model = %q", cfg.LLM.Model)
	}
	if cfg.LLM.Timeout != 60*time.Second || cfg.LLM.MaxRepairAttempts != 2 {
		t.Errorf("unexpected LLM defaults: %+v", cfg.LLM)
	}
}

func TestLoadAPI_LLMProviderSelection(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		wantErr []string // substrings that must all appear; empty means success
	}{
		{
			name:    "provider missing is an error, not an implicit mock",
			env:     map[string]string{"LLM_PROVIDER": ""},
			wantErr: []string{"LLM_PROVIDER: is required"},
		},
		{
			name:    "provider whitespace only",
			env:     map[string]string{"LLM_PROVIDER": "   "},
			wantErr: []string{"LLM_PROVIDER: is required"},
		},
		{
			name:    "unknown provider",
			env:     map[string]string{"LLM_PROVIDER": "openai"},
			wantErr: []string{`LLM_PROVIDER: must be "mock" or "anthropic", got "openai"`},
		},
		{
			name:    "provider value is case sensitive",
			env:     map[string]string{"LLM_PROVIDER": "Mock"},
			wantErr: []string{`got "Mock"`},
		},
		{
			name:    "anthropic without key fails instead of falling back to mock",
			env:     map[string]string{"LLM_PROVIDER": "anthropic"},
			wantErr: []string{"ANTHROPIC_API_KEY: is required when LLM_PROVIDER=anthropic", "no automatic fallback"},
		},
		{
			name:    "anthropic with blank key fails",
			env:     map[string]string{"LLM_PROVIDER": "anthropic", "ANTHROPIC_API_KEY": "  "},
			wantErr: []string{"ANTHROPIC_API_KEY: is required"},
		},
		{
			name: "anthropic with key succeeds",
			env:  map[string]string{"LLM_PROVIDER": "anthropic", "ANTHROPIC_API_KEY": "test-key"},
		},
		{
			name: "mock ignores a present key",
			env:  map[string]string{"LLM_PROVIDER": "mock", "ANTHROPIC_API_KEY": "test-key"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := LoadAPI(env(merge(validAPIEnv, tt.env)))
			if len(tt.wantErr) == 0 {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tt.wantErr)
			}
			for _, want := range tt.wantErr {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not contain %q", err, want)
				}
			}
		})
	}
}

func TestLoadAPI_ProviderVariableAbsent(t *testing.T) {
	_, err := LoadAPI(env(map[string]string{"DATABASE_URL": "postgres://x"}))
	if err == nil || !strings.Contains(err.Error(), "LLM_PROVIDER: is required") {
		t.Fatalf("expected LLM_PROVIDER required error, got %v", err)
	}
}

func TestLoadAPI_CollectsAllErrors(t *testing.T) {
	_, err := LoadAPI(env(map[string]string{
		"LLM_PROVIDER": "anthropic",
		"LLM_TIMEOUT":  "soon",
	}))
	if err == nil {
		t.Fatal("expected error")
	}
	for _, want := range []string{"DATABASE_URL: is required", "ANTHROPIC_API_KEY", `LLM_TIMEOUT: must be a Go duration`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not contain %q", err, want)
		}
	}
}

func TestLLM_LogValueHidesAPIKey(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	logger.Info("cfg", "llm", LLM{Provider: LLMProviderAnthropic, APIKey: "sk-ant-secret-value", Model: "m"})

	out := buf.String()
	if strings.Contains(out, "sk-ant-secret-value") {
		t.Fatalf("API key leaked into log output: %s", out)
	}
	if !strings.Contains(out, `"api_key_set":true`) {
		t.Errorf("expected api_key_set=true in %s", out)
	}
}

var validWorkerEnv = map[string]string{
	"DATABASE_URL": "postgres://scc:scc@localhost:5432/scc",
}

func TestLoadWorker_Defaults(t *testing.T) {
	cfg, err := LoadWorker(env(validWorkerEnv))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := Worker{
		HTTPAddr:              ":8081",
		DatabaseURL:           validWorkerEnv["DATABASE_URL"],
		ProviderBaseURL:       "http://mock-provider:8090",
		RateLimitPerChannel:   100,
		DispatchConcurrency:   32,
		ClaimBatch:            50,
		SendTimeout:           5 * time.Second,
		LeaseDuration:         30 * time.Second,
		MaxAttemptsTotal:      8,
		MaxErrorAttempts:      5,
		RetryBase:             time.Second,
		RetryCap:              60 * time.Second,
		RetryAfterMax:         300 * time.Second,
		DeliveryDeadline:      30 * time.Minute,
		LockHeartbeatInterval: 2 * time.Second,
		LockHeartbeatTimeout:  time.Second,
	}
	if cfg != want {
		t.Errorf("defaults mismatch\n got: %+v\nwant: %+v", cfg, want)
	}
}

func TestLoadWorker_Validation(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		wantErr string
	}{
		{"rate above case limit", map[string]string{"RATE_LIMIT_PER_CHANNEL": "101"}, "RATE_LIMIT_PER_CHANNEL: must be between 1 and 100"},
		{"rate zero", map[string]string{"RATE_LIMIT_PER_CHANNEL": "0"}, "RATE_LIMIT_PER_CHANNEL"},
		{"rate not a number", map[string]string{"RATE_LIMIT_PER_CHANNEL": "fast"}, `RATE_LIMIT_PER_CHANNEL: must be an integer, got "fast"`},
		{"attempts above DB CHECK", map[string]string{"MAX_ATTEMPTS_TOTAL": "9"}, "MAX_ATTEMPTS_TOTAL: must be between 1 and 8"},
		{"error attempts above total", map[string]string{"MAX_ATTEMPTS_TOTAL": "4", "MAX_ERROR_ATTEMPTS": "5"}, "MAX_ERROR_ATTEMPTS"},
		{"lease not longer than send timeout", map[string]string{"SEND_TIMEOUT": "30s", "LEASE_DURATION": "30s"}, "LEASE_DURATION: must be greater than SEND_TIMEOUT"},
		{"retry cap below base", map[string]string{"RETRY_BASE": "10s", "RETRY_CAP": "5s"}, "RETRY_CAP"},
		{"heartbeat timeout not below interval", map[string]string{"LOCK_HEARTBEAT_TIMEOUT": "2s"}, "LOCK_HEARTBEAT_TIMEOUT"},
		{"bad duration", map[string]string{"DELIVERY_DEADLINE": "30"}, `DELIVERY_DEADLINE: must be a Go duration`},
		{"zero concurrency", map[string]string{"DISPATCH_CONCURRENCY": "0"}, "DISPATCH_CONCURRENCY"},
		{"missing database", map[string]string{"DATABASE_URL": ""}, "DATABASE_URL: is required"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := LoadWorker(env(merge(validWorkerEnv, tt.env)))
			if err == nil {
				t.Fatalf("expected error containing %q", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error %q does not contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestLoadWorker_DoesNotNeedLLMSettings(t *testing.T) {
	if _, err := LoadWorker(env(validWorkerEnv)); err != nil {
		t.Fatalf("worker must not require LLM settings: %v", err)
	}
}

var validProviderEnv = map[string]string{
	"PROVIDER_DATABASE_URL": "postgres://scc:scc@localhost:5432/provider",
}

func TestLoadMockProvider_Defaults(t *testing.T) {
	cfg, err := LoadMockProvider(env(validProviderEnv))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := MockProvider{
		HTTPAddr:    ":8090",
		DatabaseURL: validProviderEnv["PROVIDER_DATABASE_URL"],
		RateLimit:   100,
		RetryAfter:  time.Second,
		ChaosSeed:   1,
	}
	if cfg != want {
		t.Errorf("defaults mismatch\n got: %+v\nwant: %+v", cfg, want)
	}
	if cfg.Admin {
		t.Error("admin endpoints must be off by default")
	}
}

func TestLoadMockProvider_Overrides(t *testing.T) {
	cfg, err := LoadMockProvider(env(merge(validProviderEnv, map[string]string{
		"PROVIDER_HTTP_ADDR":           ":9999",
		"PROVIDER_ADMIN":               "true",
		"PROVIDER_RATE_LIMIT":          "7",
		"PROVIDER_RETRY_AFTER":         "3s",
		"CHAOS_SEED":                   "-42",
		"CHAOS_5XX_RATE":               "0.05",
		"CHAOS_429_RATE":               "0.05",
		"CHAOS_PERMANENT_RATE":         "0.1",
		"CHAOS_DROP_AFTER_ACCEPT_RATE": "0.1",
		"LATENCY_MIN":                  "5ms",
		"LATENCY_MAX":                  "20ms",
	})))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := MockProvider{
		HTTPAddr: ":9999", DatabaseURL: validProviderEnv["PROVIDER_DATABASE_URL"], Admin: true,
		RateLimit: 7, RetryAfter: 3 * time.Second, ChaosSeed: -42,
		Chaos5xxRate: 0.05, Chaos429Rate: 0.05, ChaosPermanentRate: 0.1, ChaosDropAfterAcceptRate: 0.1,
		LatencyMin: 5 * time.Millisecond, LatencyMax: 20 * time.Millisecond,
	}
	if cfg != want {
		t.Errorf("overrides mismatch\n got: %+v\nwant: %+v", cfg, want)
	}
}

func TestLoadMockProvider_Validation(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		wantErr string
	}{
		{"database url missing", map[string]string{"PROVIDER_DATABASE_URL": ""}, "PROVIDER_DATABASE_URL: is required"},
		{"admin not a bool", map[string]string{"PROVIDER_ADMIN": "yes please"}, `PROVIDER_ADMIN: must be true or false, got "yes please"`},
		{"rate limit zero", map[string]string{"PROVIDER_RATE_LIMIT": "0"}, "PROVIDER_RATE_LIMIT: must be at least 1"},
		{"rate limit not a number", map[string]string{"PROVIDER_RATE_LIMIT": "lots"}, `PROVIDER_RATE_LIMIT: must be an integer, got "lots"`},
		{"retry after below one second", map[string]string{"PROVIDER_RETRY_AFTER": "500ms"}, "PROVIDER_RETRY_AFTER: must be at least 1s"},
		{"retry after not a duration", map[string]string{"PROVIDER_RETRY_AFTER": "soon"}, "PROVIDER_RETRY_AFTER: must be a Go duration"},
		{"seed not an integer", map[string]string{"CHAOS_SEED": "1.5"}, `CHAOS_SEED: must be an integer, got "1.5"`},
		{"rate above one", map[string]string{"CHAOS_5XX_RATE": "1.5"}, "CHAOS_5XX_RATE: must be a number between 0 and 1"},
		{"rate negative", map[string]string{"CHAOS_429_RATE": "-0.1"}, "CHAOS_429_RATE: must be a number between 0 and 1"},
		{"rate NaN", map[string]string{"CHAOS_PERMANENT_RATE": "NaN"}, "CHAOS_PERMANENT_RATE: must be a number between 0 and 1"},
		{"rate not a number", map[string]string{"CHAOS_DROP_AFTER_ACCEPT_RATE": "some"}, "CHAOS_DROP_AFTER_ACCEPT_RATE: must be a number"},
		{"rates sum above one", map[string]string{"CHAOS_5XX_RATE": "0.6", "CHAOS_429_RATE": "0.6"}, "CHAOS_*_RATE: rates are exclusive outcomes and must sum to at most 1"},
		{"latency max below min", map[string]string{"LATENCY_MIN": "20ms", "LATENCY_MAX": "5ms"}, "LATENCY_MAX: must be greater than or equal to LATENCY_MIN"},
		{"latency negative", map[string]string{"LATENCY_MIN": "-1s"}, "LATENCY_MIN: must not be negative"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := LoadMockProvider(env(merge(validProviderEnv, tt.env)))
			if err == nil {
				t.Fatalf("expected error containing %q", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error %q does not contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestLoadMockProvider_RatesSummingToExactlyOneAreAllowed(t *testing.T) {
	_, err := LoadMockProvider(env(merge(validProviderEnv, map[string]string{
		"CHAOS_5XX_RATE": "0.25", "CHAOS_429_RATE": "0.25", "CHAOS_PERMANENT_RATE": "0.25", "CHAOS_DROP_AFTER_ACCEPT_RATE": "0.25",
	})))
	if err != nil {
		t.Fatalf("sum of exactly 1 must be accepted: %v", err)
	}
}

func TestLoadAPI_DeliveryDeadline(t *testing.T) {
	cfg, err := LoadAPI(env(validAPIEnv))
	if err != nil || cfg.DeliveryDeadline != 30*time.Minute {
		t.Fatalf("default: %v %v", cfg.DeliveryDeadline, err)
	}
	cfg, err = LoadAPI(env(merge(validAPIEnv, map[string]string{"DELIVERY_DEADLINE": "10m"})))
	if err != nil || cfg.DeliveryDeadline != 10*time.Minute {
		t.Fatalf("override: %v %v", cfg.DeliveryDeadline, err)
	}
	for _, bad := range []string{"0s", "-5m", "soon"} {
		if _, err := LoadAPI(env(merge(validAPIEnv, map[string]string{"DELIVERY_DEADLINE": bad}))); err == nil ||
			!strings.Contains(err.Error(), "DELIVERY_DEADLINE") {
			t.Errorf("%q: err = %v", bad, err)
		}
	}
}
