package health

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"smartcampaigncomposer/internal/dispatch"
)

// Delivery health states.
const (
	StateHealthy  = "healthy"
	StateDegraded = "degraded"
	StateDown     = "down"
	StateUnknown  = "unknown"
)

// DeliveryWindow is the period the delivery health report looks at.
const DeliveryWindow = 60 * time.Second

// Thresholds on the success rate of recent attempts.
const (
	healthyRate  = 0.9
	degradedRate = 0.5
	// minAttempts is the number of attempts below which the rate says
	// nothing; the channel is then "unknown" (or "down" with a stuck queue).
	minAttempts = 5
)

// ChannelHealth is the health of one channel's sending in the last
// DeliveryWindow.
type ChannelHealth struct {
	State         string  `json:"state"`
	Attempts      int     `json:"attempts"`
	SuccessRate   float64 `json:"success_rate"`
	ThrottleRate  float64 `json:"throttle_rate"`
	NoResponse    float64 `json:"no_response_rate"` // ambiguous attempts: timeout or connection lost
	P95LatencyMS  *int    `json:"p95_latency_ms"`
	DueDeliveries int     `json:"due_deliveries"`
	LockOwner     string  `json:"lock_owner"`
	Reason        string  `json:"reason"`
}

// DeliveryReport is the response of GET /api/v1/health/delivery.
type DeliveryReport struct {
	WindowSeconds int                      `json:"window_seconds"`
	Channels      map[string]ChannelHealth `json:"channels"`
	At            time.Time                `json:"at"`
}

// classify turns counts into a state and the reason for it. Pure, so it is
// tested as a table.
func classify(attempts int, successRate float64, due int, lockOwner string) (state, reason string) {
	switch {
	case attempts < minAttempts && due > 0 && lockOwner == "":
		return StateDown, "work is waiting and no worker holds the channel lock"
	case attempts < minAttempts:
		return StateUnknown, fmt.Sprintf("fewer than %d attempts in the last %ds", minAttempts, int(DeliveryWindow.Seconds()))
	case successRate >= healthyRate:
		return StateHealthy, ""
	case successRate >= degradedRate:
		return StateDegraded, fmt.Sprintf("success rate %.0f%% is below %.0f%%", successRate*100, healthyRate*100)
	default:
		return StateDown, fmt.Sprintf("success rate %.0f%% is below %.0f%%", successRate*100, degradedRate*100)
	}
}

// DeliveryHealth reads the report from delivery_attempts, the queue and the
// advisory locks. It looks at what workers recorded, so it also works from
// the API process, and it never calls the provider.
func DeliveryHealth(ctx context.Context, pool *pgxpool.Pool) (DeliveryReport, error) {
	rep := DeliveryReport{WindowSeconds: int(DeliveryWindow.Seconds()), Channels: map[string]ChannelHealth{}, At: time.Now().UTC()}
	for _, ch := range []string{"sms", "email"} {
		var h ChannelHealth
		var p95 *float64
		var sent, throttled, noResp int
		err := pool.QueryRow(ctx, `
			SELECT count(*),
			       count(*) FILTER (WHERE a.outcome IN ('sent', 'replayed')),
			       count(*) FILTER (WHERE a.outcome = 'throttled'),
			       count(*) FILTER (WHERE a.outcome = 'ambiguous'),
			       percentile_cont(0.95) WITHIN GROUP (ORDER BY a.latency_ms) FILTER (WHERE a.latency_ms IS NOT NULL)
			FROM delivery_attempts a JOIN deliveries d ON d.id = a.delivery_id
			WHERE d.channel = $1 AND a.finished_at > now() - make_interval(secs => $2)
			  AND a.outcome IS NOT NULL AND a.outcome <> 'lease_expired'`,
			ch, DeliveryWindow.Seconds()).Scan(&h.Attempts, &sent, &throttled, &noResp, &p95)
		if err != nil {
			return DeliveryReport{}, fmt.Errorf("delivery health %s: %w", ch, err)
		}
		if h.Attempts > 0 {
			n := float64(h.Attempts)
			h.SuccessRate, h.ThrottleRate, h.NoResponse = float64(sent)/n, float64(throttled)/n, float64(noResp)/n
		}
		if p95 != nil {
			v := int(*p95 + 0.5)
			h.P95LatencyMS = &v
		}
		if err := pool.QueryRow(ctx, `
			SELECT count(*) FROM deliveries d JOIN campaigns c ON c.id = d.campaign_id
			WHERE d.channel = $1 AND c.status = 'sending'
			  AND d.status IN ('pending', 'retry_scheduled') AND d.next_attempt_at <= now()`, ch).Scan(&h.DueDeliveries); err != nil {
			return DeliveryReport{}, fmt.Errorf("delivery health %s: %w", ch, err)
		}
		app, err := dispatch.LockOwner(ctx, pool, ch)
		if err != nil {
			return DeliveryReport{}, err
		}
		h.LockOwner = workerFromApplicationName(app, ch)
		h.State, h.Reason = classify(h.Attempts, h.SuccessRate, h.DueDeliveries, h.LockOwner)
		rep.Channels[ch] = h
	}
	return rep, nil
}

// workerFromApplicationName extracts the worker id from the lock session's
// application_name ("scc-worker <channel> <worker id>").
func workerFromApplicationName(app, channel string) string {
	return strings.TrimPrefix(app, "scc-worker "+channel+" ")
}

// DeliveryHandler serves GET /api/v1/health/delivery.
func DeliveryHandler(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), checkTimeout)
		defer cancel()
		rep, err := DeliveryHealth(ctx, pool)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": "INTERNAL", "message": "could not read delivery health"}})
			return
		}
		_ = json.NewEncoder(w).Encode(rep)
	}
}
