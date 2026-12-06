//go:build integration

package health_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"smartcampaigncomposer/internal/delivery/deliverytest"
	"smartcampaigncomposer/internal/dispatch"
	"smartcampaigncomposer/internal/health"
	"smartcampaigncomposer/internal/store"
	"smartcampaigncomposer/internal/testutil/pgtest"
)

func TestMigrationsCheck(t *testing.T) {
	pool := pgtest.NewMigratedPool(t)
	check := health.MigrationsCheck(pool)
	if err := check.Fn(context.Background()); err != nil {
		t.Fatalf("migrated database: %v", err)
	}
	if _, err := pool.Exec(context.Background(),
		`UPDATE goose_db_version SET is_applied = false WHERE version_id = (SELECT max(version_id) FROM goose_db_version)`); err != nil {
		t.Fatal(err)
	}
	if err := check.Fn(context.Background()); err == nil || !strings.Contains(err.Error(), "needs") {
		t.Errorf("schema behind the binary must not be ready: %v", err)
	}

	empty := pgtest.NewPool(t, pgtest.NewDatabase(t, ""))
	if err := health.MigrationsCheck(empty).Fn(context.Background()); err == nil {
		t.Error("an unmigrated database must not be ready")
	}
}

func TestDatabaseCheck_FailsWhenThePoolIsClosed(t *testing.T) {
	pool := pgtest.NewMigratedPool(t)
	if err := health.DatabaseCheck(pool).Fn(context.Background()); err != nil {
		t.Fatal(err)
	}
	pool.Close()
	if err := health.DatabaseCheck(pool).Fn(context.Background()); err == nil {
		t.Error("closed pool must fail the check")
	}
}

// holdLock takes the channel's dispatch lock from a session named like a worker's.
func holdLock(t *testing.T, dbURL, worker, channel string) {
	t.Helper()
	cfg, err := pgx.ParseConfig(dbURL)
	if err != nil {
		t.Fatal(err)
	}
	cfg.RuntimeParams["application_name"] = dispatch.ApplicationName(worker, channel)
	conn, err := pgx.ConnectConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	var ok bool
	if err := conn.QueryRow(context.Background(), `SELECT pg_try_advisory_lock($1, $2)`,
		dispatch.LockNamespace, lockKey(t, channel)).Scan(&ok); err != nil || !ok {
		t.Fatalf("lock: %v %v", ok, err)
	}
}

// lockKey mirrors dispatch's per-channel key (ARCHITECTURE §7.1): sms 1, email 2.
func lockKey(t *testing.T, channel string) int32 {
	t.Helper()
	switch channel {
	case "sms":
		return 1
	case "email":
		return 2
	}
	t.Fatalf("unknown channel %q", channel)
	return 0
}

// recordAttempts writes n finished attempts with outcome for fresh deliveries.
func recordAttempts(t *testing.T, pool *pgxpool.Pool, campaign, channel, outcome string, n int) {
	t.Helper()
	for range n {
		id := deliverytest.Delivery(t, pool, campaign, channel, nil)
		if _, err := pool.Exec(context.Background(), `
			INSERT INTO delivery_attempts (delivery_id, attempt_no, lease_token, started_at, finished_at, outcome, latency_ms)
			VALUES ($1, 1, gen_random_uuid(), now() - interval '1 second', now(), $2, 40)`, id, outcome); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDeliveryHealth(t *testing.T) {
	dbURL := pgtest.NewDatabase(t, store.DatabaseSCC)
	pool := pgtest.NewPool(t, dbURL)
	ctx := context.Background()

	rep, err := health.DeliveryHealth(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	for _, ch := range []string{"sms", "email"} {
		if h := rep.Channels[ch]; h.State != health.StateUnknown || h.LockOwner != "" || h.Attempts != 0 {
			t.Errorf("idle %s = %+v", ch, h)
		}
	}

	// Work is due, nobody holds the lock: sms is down.
	camp := deliverytest.Campaign(t, pool, "sending")
	deliverytest.Bulk(t, pool, camp, "sms", 3)
	rep, _ = health.DeliveryHealth(ctx, pool)
	if h := rep.Channels["sms"]; h.State != health.StateDown || h.DueDeliveries != 3 {
		t.Errorf("sms with no owner = %+v", h)
	}
	if h := rep.Channels["email"]; h.State != health.StateUnknown {
		t.Errorf("email must be unaffected: %+v", h)
	}

	// A worker takes the lock: the owner is reported.
	holdLock(t, dbURL, "w-test", "sms")
	rep, _ = health.DeliveryHealth(ctx, pool)
	if h := rep.Channels["sms"]; h.LockOwner != "w-test" || h.State != health.StateUnknown {
		t.Errorf("sms with owner = %+v", h)
	}

	// 9 sent + 1 throttled: 90% success is healthy; p95 and throttle rate are reported.
	recordAttempts(t, pool, camp, "sms", "sent", 9)
	recordAttempts(t, pool, camp, "sms", "throttled", 1)
	rep, _ = health.DeliveryHealth(ctx, pool)
	h := rep.Channels["sms"]
	if h.State != health.StateHealthy || h.Attempts != 10 || h.SuccessRate != 0.9 || h.ThrottleRate != 0.1 ||
		h.P95LatencyMS == nil || *h.P95LatencyMS != 40 || h.Reason != "" {
		t.Errorf("sms healthy = %+v", h)
	}

	// Email: 6 attempts, 3 sent: 50% success is degraded; ambiguous counts as no response.
	recordAttempts(t, pool, camp, "email", "sent", 3)
	recordAttempts(t, pool, camp, "email", "ambiguous", 3)
	rep, _ = health.DeliveryHealth(ctx, pool)
	if e := rep.Channels["email"]; e.State != health.StateDegraded || e.NoResponse != 0.5 || e.Reason == "" {
		t.Errorf("email degraded = %+v", e)
	}

	// Email at 0% is down; lease_expired attempts are not counted at all.
	recordAttempts(t, pool, camp, "email", "retryable", 20)
	recordAttempts(t, pool, camp, "email", "lease_expired", 50)
	rep, _ = health.DeliveryHealth(ctx, pool)
	if e := rep.Channels["email"]; e.State != health.StateDown || e.Attempts != 26 {
		t.Errorf("email down = %+v", e)
	}
}

func TestReadyz_StaysGreenWhileTheProviderIsDown(t *testing.T) {
	pool := pgtest.NewMigratedPool(t)
	// The readiness checks know nothing about the provider; this pins that
	// nothing was added that would call it (an unreachable address must not matter).
	t.Setenv("PROVIDER_BASE_URL", "http://127.0.0.1:1")
	rec := httptest.NewRecorder()
	health.ReadyHandler(health.DatabaseCheck(pool), health.MigrationsCheck(pool))(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestMetricsScrape_ReadsDeliveriesAndQueueFromTheDatabase(t *testing.T) {
	pool := pgtest.NewMigratedPool(t)
	camp := deliverytest.Campaign(t, pool, "sending")
	deliverytest.Bulk(t, pool, camp, "sms", 4)
	deliverytest.Delivery(t, pool, camp, "email", map[string]any{"status": "sent", "final_reason": "sent", "sent_at": time.Now(), "provider_message_id": "pm-1"})

	m := health.NewMetrics(pool)
	rec := httptest.NewRecorder()
	m.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	body := rec.Body.String()
	if !strings.Contains(body, `scc_queue_depth{channel="sms",status="pending"} 4`) {
		t.Errorf("queue depth missing:\n%s", grepLines(body, "scc_queue_depth"))
	}
	if !strings.Contains(body, `scc_deliveries_total{channel="email",final_reason="sent"} 1`) {
		t.Errorf("deliveries_total missing:\n%s", grepLines(body, "scc_deliveries_total"))
	}

	// Handler JSON helper: the delivery health endpoint answers 200 with JSON.
	rec = httptest.NewRecorder()
	health.DeliveryHandler(pool)(rec, httptest.NewRequest("GET", "/api/v1/health/delivery", nil))
	var out map[string]any
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
}

func grepLines(s, sub string) string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if strings.Contains(l, sub) {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}
