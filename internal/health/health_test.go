package health

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"

	"smartcampaigncomposer/internal/config"
)

func TestClassify(t *testing.T) {
	tests := []struct {
		name     string
		attempts int
		rate     float64
		due      int
		owner    string
		want     string
	}{
		{"no traffic, nothing waiting", 0, 0, 0, "", StateUnknown},
		{"no traffic, owner present, nothing due", 0, 0, 0, "w1", StateUnknown},
		{"work waiting and nobody owns the lock", 0, 0, 12, "", StateDown},
		{"work waiting, owner present, no attempts yet", 0, 0, 12, "w1", StateUnknown},
		{"too few attempts to judge", minAttempts - 1, 0, 0, "w1", StateUnknown},
		{"all good", 100, 1, 0, "w1", StateHealthy},
		{"exactly the healthy bound", 100, healthyRate, 0, "w1", StateHealthy},
		{"just under the healthy bound", 100, healthyRate - 0.01, 0, "w1", StateDegraded},
		{"exactly the degraded bound", 100, degradedRate, 0, "w1", StateDegraded},
		{"just under the degraded bound", 100, degradedRate - 0.01, 0, "w1", StateDown},
		{"nothing succeeds", 50, 0, 0, "w1", StateDown},
		{"enough attempts and no owner: the rate decides", 20, 1, 5, "", StateHealthy},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, reason := classify(tt.attempts, tt.rate, tt.due, tt.owner)
			if got != tt.want {
				t.Errorf("state = %s (%s), want %s", got, reason, tt.want)
			}
			if (got == StateHealthy) != (reason == "") {
				t.Errorf("reason %q must be empty exactly when healthy", reason)
			}
		})
	}
}

func TestWorkerFromApplicationName(t *testing.T) {
	if got := workerFromApplicationName("scc-worker sms host-ab12", "sms"); got != "host-ab12" {
		t.Errorf("got %q", got)
	}
	if got := workerFromApplicationName("", "sms"); got != "" {
		t.Errorf("no owner must stay empty, got %q", got)
	}
}

func TestReadyHandler(t *testing.T) {
	ok := Check{Name: "a", Fn: func(context.Context) error { return nil }}
	bad := Check{Name: "b", Fn: func(context.Context) error { return errors.New("broken") }}
	get := func(checks ...Check) (int, map[string]any) {
		rec := httptest.NewRecorder()
		ReadyHandler(checks...)(rec, httptest.NewRequest("GET", "/readyz", nil))
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return rec.Code, body
	}
	if code, body := get(ok, ok); code != 200 || body["status"] != "ready" {
		t.Errorf("all ok: %d %v", code, body)
	}
	code, body := get(ok, bad)
	if code != http.StatusServiceUnavailable || body["status"] != "not_ready" {
		t.Fatalf("one failing: %d %v", code, body)
	}
	checks := body["checks"].(map[string]any)
	if checks["a"] != "ok" || checks["b"] != "broken" {
		t.Errorf("checks = %v", checks)
	}
	if code, _ := get(); code != 200 {
		t.Errorf("no checks = %d", code)
	}
}

func TestReadyHandler_ABlockedCheckCannotHangTheProbe(t *testing.T) {
	slow := Check{Name: "slow", Fn: func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }}
	rec := httptest.NewRecorder()
	start := time.Now()
	ReadyHandler(slow)(rec, httptest.NewRequest("GET", "/readyz", nil))
	if rec.Code != 503 || time.Since(start) > 5*time.Second {
		t.Errorf("%d after %v", rec.Code, time.Since(start))
	}
}

func TestLLMConfigCheck(t *testing.T) {
	for name, tc := range map[string]struct {
		cfg config.LLM
		ok  bool
	}{
		"mock":                {config.LLM{Provider: config.LLMProviderMock}, true},
		"anthropic with key":  {config.LLM{Provider: config.LLMProviderAnthropic, APIKey: "k", Model: "m"}, true},
		"anthropic, no key":   {config.LLM{Provider: config.LLMProviderAnthropic, Model: "m"}, false},
		"anthropic, no model": {config.LLM{Provider: config.LLMProviderAnthropic, APIKey: "k"}, false},
		"unset":               {config.LLM{}, false},
		"other":               {config.LLM{Provider: "openai", APIKey: "k"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			err := LLMConfigCheck(tc.cfg).Fn(context.Background())
			if (err == nil) != tc.ok {
				t.Errorf("err = %v, ok = %v", err, tc.ok)
			}
			if err != nil && strings.Contains(err.Error(), "k") && tc.cfg.APIKey == "secret" {
				t.Error("the key must not appear in the error")
			}
		})
	}
}

func TestLoopsCheck(t *testing.T) {
	m := NewMetrics(nil)
	now := time.Unix(1000, 0)
	m.timeNow = func() time.Time { return now }
	check := LoopsCheck(m, []string{"sms", "email"}, 15*time.Second)

	if err := check.Fn(context.Background()); err == nil || !strings.Contains(err.Error(), "email") || !strings.Contains(err.Error(), "sms") {
		t.Errorf("before any tick: %v", err)
	}
	m.Tick("sms")
	m.Tick("email")
	if err := check.Fn(context.Background()); err != nil {
		t.Errorf("fresh ticks: %v", err)
	}
	now = now.Add(10 * time.Second)
	m.Tick("sms")
	now = now.Add(10 * time.Second) // email last ticked 20 s ago, sms 10 s ago
	err := check.Fn(context.Background())
	if err == nil || !strings.Contains(err.Error(), "email") || strings.Contains(err.Error(), "sms") {
		t.Errorf("stale email loop: %v", err)
	}
}

func TestMetrics_HooksAndNames(t *testing.T) {
	m := NewMetrics(nil)
	m.LLMCall("segment", "valid")
	m.LLMCall("segment", "valid")
	m.LLMCall("content", "invalid")
	m.Attempt("sms", "sent", 40*time.Millisecond)
	m.Attempt("sms", "throttled", 5*time.Millisecond)
	m.RetryAfterClamped("sms")
	m.LimiterRate("sms", 47.5)
	m.LockHeld("sms", true)
	m.LockHeld("email", true)
	m.LockHeld("email", false)

	rec := httptest.NewRecorder()
	m.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	body := rec.Body.String()
	for _, want := range []string{
		`scc_llm_calls_total{kind="segment",outcome="valid"} 2`,
		`scc_llm_calls_total{kind="content",outcome="invalid"} 1`,
		`scc_send_attempts_total{channel="sms",class="sent"} 1`,
		`scc_throttled_total{channel="sms"} 1`,
		`scc_retry_after_clamped_total{channel="sms"} 1`,
		`scc_limiter_rate{channel="sms"} 47.5`,
		`scc_dispatch_lock_held{channel="sms"} 1`,
		`scc_dispatch_lock_held{channel="email"} 0`,
		`scc_send_latency_seconds_count{channel="sms"} 2`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics lack %q", want)
		}
	}
	if n := testutil.CollectAndCount(m.llmCalls); n != 2 {
		t.Errorf("series = %d", n)
	}
}
