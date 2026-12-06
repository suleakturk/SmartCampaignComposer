// Package health holds the readiness checks, the delivery health report and
// the Prometheus metrics (ARCHITECTURE "Sağlık ve metrikler"). Readiness is
// about whether this process can do its job; the state of the SMS and e-mail
// provider is reported separately and never turns readiness red (D-13).
package health

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"smartcampaigncomposer/internal/config"
	"smartcampaigncomposer/internal/store"
)

// Check is one readiness condition.
type Check struct {
	Name string
	Fn   func(ctx context.Context) error
}

// checkTimeout bounds the whole readiness evaluation.
const checkTimeout = 3 * time.Second

// ReadyHandler answers GET /readyz: 200 when every check passes, 503 with the
// failing checks otherwise. Error texts are the checks' own messages.
func ReadyHandler(checks ...Check) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), checkTimeout)
		defer cancel()
		results := map[string]string{}
		ready := true
		for _, c := range checks {
			if err := c.Fn(ctx); err != nil {
				results[c.Name] = err.Error()
				ready = false
			} else {
				results[c.Name] = "ok"
			}
		}
		status, code := "ready", http.StatusOK
		if !ready {
			status, code = "not_ready", http.StatusServiceUnavailable
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(map[string]any{"status": status, "checks": results})
	}
}

// DatabaseCheck pings the database.
func DatabaseCheck(pool *pgxpool.Pool) Check {
	return Check{Name: "database", Fn: func(ctx context.Context) error {
		if err := pool.Ping(ctx); err != nil {
			return fmt.Errorf("database unreachable: %w", err)
		}
		return nil
	}}
}

// MigrationsCheck verifies that the database has every migration the binary
// embeds (a binary newer than its schema is not ready).
func MigrationsCheck(pool *pgxpool.Pool) Check {
	return Check{Name: "migrations", Fn: func(ctx context.Context) error {
		want, err := store.LatestVersion(store.DatabaseSCC)
		if err != nil {
			return err
		}
		got, err := store.AppliedVersion(ctx, pool)
		if err != nil {
			return err
		}
		if got < want {
			return fmt.Errorf("schema is at version %d, this build needs %d", got, want)
		}
		return nil
	}}
}

// LLMConfigCheck verifies the LLM configuration is usable. It does not call
// the provider: a provider outage must not make the API unready.
func LLMConfigCheck(cfg config.LLM) Check {
	return Check{Name: "llm_config", Fn: func(context.Context) error {
		switch cfg.Provider {
		case config.LLMProviderMock:
			return nil
		case config.LLMProviderAnthropic:
			if cfg.APIKey == "" || cfg.Model == "" {
				return errors.New("anthropic provider needs an API key and a model")
			}
			return nil
		default:
			return fmt.Errorf("unknown LLM provider %q", cfg.Provider)
		}
	}}
}

// LoopsCheck reports not ready when a dispatcher loop has not ticked within
// maxAge. Used by the worker; holding the channel lock is not required (a
// standby worker is ready).
func LoopsCheck(m *Metrics, channels []string, maxAge time.Duration) Check {
	return Check{Name: "dispatchers", Fn: func(context.Context) error {
		var stale []string
		for _, ch := range channels {
			if age, ok := m.sinceTick(ch); !ok || age > maxAge {
				stale = append(stale, ch)
			}
		}
		sort.Strings(stale)
		if len(stale) > 0 {
			return fmt.Errorf("dispatcher loop not running for: %v", stale)
		}
		return nil
	}}
}
