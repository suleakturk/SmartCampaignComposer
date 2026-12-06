//go:build integration

package dispatch_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"smartcampaigncomposer/internal/config"
	"smartcampaigncomposer/internal/delivery"
	dt "smartcampaigncomposer/internal/delivery/deliverytest"
	"smartcampaigncomposer/internal/dispatch"
	"smartcampaigncomposer/internal/mockprovider"
	"smartcampaigncomposer/internal/ratelimit"
	"smartcampaigncomposer/internal/store"
	"smartcampaigncomposer/internal/testutil/pgtest"
)

// ── harness ──────────────────────────────────────────────────────────────────

type env struct {
	t        *testing.T
	dbURL    string
	pool     *pgxpool.Pool
	provPool *pgxpool.Pool
	provURL  string
	campaign string
	rec      *recorder
}

func newEnv(t *testing.T, provider func(*config.MockProvider)) *env {
	t.Helper()
	dbURL := pgtest.NewDatabase(t, store.DatabaseSCC)
	pool := pgtest.NewPool(t, dbURL)
	provPool := pgtest.NewPool(t, pgtest.NewDatabase(t, store.DatabaseProvider))
	cfg := config.MockProvider{RateLimit: 100000, RetryAfter: time.Second, Admin: true, ChaosSeed: 1}
	if provider != nil {
		provider(&cfg)
	}
	mux := http.NewServeMux()
	mockprovider.New(mockprovider.Options{Pool: provPool, Config: cfg}).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &env{t: t, dbURL: dbURL, pool: pool, provPool: provPool, provURL: srv.URL,
		campaign: dt.Campaign(t, pool, "sending"), rec: &recorder{}}
}

var fastPolicy = delivery.Policy{MaxAttemptsTotal: 8, MaxErrorAttempts: 5, RetryBase: 20 * time.Millisecond,
	RetryCap: 200 * time.Millisecond, RetryAfterMax: 2 * time.Second, Lease: 5 * time.Second}

const margin = 300 * time.Millisecond

func fastTimings() dispatch.Timings {
	hb, hbTimeout := 200*time.Millisecond, 100*time.Millisecond
	return dispatch.Timings{IdlePoll: 20 * time.Millisecond, LockRetry: 50 * time.Millisecond,
		HeartbeatInterval: hb, HeartbeatTimeout: hbTimeout,
		// The production formula (DefaultTimings) with a shorter margin.
		HandoverGrace: max(hb+hbTimeout, dispatch.ReservationTTL) + margin}
}

func (e *env) dispatcher(worker, channel string, mutate func(*dispatch.Config)) *dispatch.Dispatcher {
	cfg := dispatch.Config{
		Channel: channel, WorkerID: worker, DatabaseURL: e.dbURL, Pool: e.pool, ProviderBaseURL: e.provURL,
		Policy: fastPolicy, RateLimit: 100, Concurrency: 8, ClaimBatch: 20, SendTimeout: 2 * time.Second,
		Timings: fastTimings(), HTTPClient: recClient{who: worker, rec: e.rec, c: &http.Client{}},
	}
	if mutate != nil {
		mutate(&cfg)
	}
	return dispatch.New(cfg)
}

// start runs d until the returned stop is called (or the test ends).
func (e *env) start(d *dispatch.Dispatcher) (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = d.Run(ctx) }()
	var once sync.Once
	stop = func() { once.Do(func() { cancel(); <-done }) }
	e.t.Cleanup(stop)
	return stop
}

func (e *env) maintenance() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		dispatch.RunMaintenance(ctx, e.pool, 100*time.Millisecond, 100*time.Millisecond, discard())
	}()
	e.t.Cleanup(func() { cancel(); <-done })
}

func discard() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func waitFor(t *testing.T, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %v waiting for %s", timeout, what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (e *env) count(sql string, args ...any) int { return dt.Count(e.t, e.pool, sql, args...) }

// recorder notes when each HTTP request starts, per worker.
type recorder struct {
	mu     sync.Mutex
	starts []stamp
}

type stamp struct {
	who string
	key string
	at  time.Time
}

func (r *recorder) all() []stamp {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := append([]stamp(nil), r.starts...)
	sort.Slice(out, func(i, j int) bool { return out[i].at.Before(out[j].at) })
	return out
}

func (r *recorder) of(who string) []time.Time {
	var out []time.Time
	for _, s := range r.all() {
		if s.who == who {
			out = append(out, s.at)
		}
	}
	return out
}

type recClient struct {
	who string
	rec *recorder
	c   *http.Client
}

func (r recClient) Do(req *http.Request) (*http.Response, error) {
	r.rec.mu.Lock()
	r.rec.starts = append(r.rec.starts, stamp{r.who, req.Header.Get("Idempotency-Key"), time.Now()})
	r.rec.mu.Unlock()
	return r.c.Do(req)
}

// maxInWindow is the largest number of starts in any half-open window w.
func maxInWindow(starts []stamp, w time.Duration) int {
	best := 0
	for i := range starts {
		n := 0
		for j := i; j < len(starts) && starts[j].at.Sub(starts[i].at) < w; j++ {
			n++
		}
		best = max(best, n)
	}
	return best
}

type providerStats struct {
	Records struct{ Accepted, Rejected int } `json:"records"`
	Totals  struct {
		WindowThrottled int `json:"window_throttled"`
	} `json:"totals"`
	Keys map[string]struct{ Requests, Accepted int }
}

func (e *env) stats() providerStats {
	e.t.Helper()
	resp, err := http.Get(e.provURL + "/admin/stats") //nolint:noctx // test helper
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	var s providerStats
	if err := json.Unmarshal(b, &s); err != nil {
		e.t.Fatalf("stats: %v %s", err, b)
	}
	return s
}

func (e *env) addRule(rule string) {
	e.t.Helper()
	resp, err := http.Post(e.provURL+"/admin/chaos/rules", "application/json", strings.NewReader(rule)) //nolint:noctx // test helper
	if err != nil || resp.StatusCode != http.StatusCreated {
		e.t.Fatalf("add rule: %v %v", err, resp)
	}
	_ = resp.Body.Close()
}

// checkAccounting asserts, for every delivery, that the provider saw no more
// requests than attempt_count (D-17) and at most one acceptance, and that a
// sent delivery carries the id of the provider's acceptance.
func (e *env) checkAccounting() {
	e.t.Helper()
	st := e.stats()
	rows, err := e.pool.Query(context.Background(), `SELECT id::text, status, attempt_count, coalesce(provider_message_id, '') FROM deliveries`)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	ids := map[string]string{}
	pr, err := e.provPool.Query(context.Background(), `SELECT idempotency_key, coalesce(provider_msg_id, '') FROM idempotency_records`)
	if err != nil {
		e.t.Fatal(err)
	}
	for pr.Next() {
		var k, v string
		_ = pr.Scan(&k, &v)
		ids[k] = v
	}
	pr.Close()
	for rows.Next() {
		var id, status, pid string
		var attempts int
		_ = rows.Scan(&id, &status, &attempts, &pid)
		k := st.Keys[id]
		if k.Requests > attempts {
			e.t.Errorf("delivery %s: provider saw %d requests, attempt_count %d", id, k.Requests, attempts)
		}
		if k.Accepted > 1 {
			e.t.Errorf("delivery %s accepted %d times", id, k.Accepted)
		}
		if status == "sent" && ids[id] != pid {
			e.t.Errorf("delivery %s: provider id %q, recorded %q", id, ids[id], pid)
		}
	}
}

// ── happy path ───────────────────────────────────────────────────────────────

func TestDispatch_DeliversEveryMessageOnceAndCompletesTheCampaign(t *testing.T) {
	e := newEnv(t, nil)
	dt.Bulk(t, e.pool, e.campaign, "sms", 120)
	dt.Bulk(t, e.pool, e.campaign, "email", 60)
	e.maintenance()
	e.start(e.dispatcher("w1", "sms", nil))
	e.start(e.dispatcher("w1", "email", nil))

	waitFor(t, 20*time.Second, "campaign completed", func() bool {
		return e.count(`SELECT count(*) FROM campaigns WHERE id = $1 AND status = 'completed'`, e.campaign) == 1
	})
	if n := e.count(`SELECT count(*) FROM deliveries WHERE status = 'sent' AND attempt_count = 1`); n != 180 {
		t.Errorf("sent on the first attempt: %d of 180", n)
	}
	if st := e.stats(); st.Records.Accepted != 180 || len(st.Keys) != 180 {
		t.Errorf("provider: %d accepted for %d keys, want 180/180", st.Records.Accepted, len(st.Keys))
	}
	e.checkAccounting()
}

func TestDispatch_SkipsRevokedConsentAndRecordsRejectionsWithoutRetry(t *testing.T) {
	e := newEnv(t, nil)
	revokedUser := dt.User(t, e.pool, "revoked", "granted")
	skipped := dt.Delivery(t, e.pool, e.campaign, "sms", map[string]any{"user_id": revokedUser})
	rejected := dt.Delivery(t, e.pool, e.campaign, "sms", map[string]any{"recipient": "12345"})
	ok := dt.Delivery(t, e.pool, e.campaign, "sms", nil)
	e.start(e.dispatcher("w1", "sms", nil))

	waitFor(t, 10*time.Second, "all terminal", func() bool {
		return e.count(`SELECT count(*) FROM deliveries WHERE status IN ('sent','failed','skipped')`) == 3
	})
	if r := dt.Get(t, e.pool, skipped); r.Status != "skipped" || r.Attempts != 0 {
		t.Errorf("revoked consent: %+v", r)
	}
	if r := dt.Get(t, e.pool, rejected); r.Status != "failed" || r.FinalReason != "rejected" || r.Attempts != 1 {
		t.Errorf("rejected: %+v", r)
	}
	if r := dt.Get(t, e.pool, ok); r.Status != "sent" {
		t.Errorf("ok: %+v", r)
	}
	if st := e.stats(); st.Keys[skipped].Requests != 0 || st.Keys[rejected].Requests != 1 {
		t.Errorf("provider requests: skipped %d (want 0), rejected %d (want 1)", st.Keys[skipped].Requests, st.Keys[rejected].Requests)
	}
}

// ── pacing ───────────────────────────────────────────────────────────────────

func TestDispatch_RequestStartsArePaced(t *testing.T) {
	e := newEnv(t, nil)
	dt.Bulk(t, e.pool, e.campaign, "sms", 60)
	e.start(e.dispatcher("w1", "sms", func(c *dispatch.Config) { c.RateLimit = 20 }))
	waitFor(t, 15*time.Second, "all sent", func() bool {
		return e.count(`SELECT count(*) FROM deliveries WHERE status = 'sent'`) == 60
	})

	starts := e.rec.all()
	if len(starts) != 60 {
		t.Fatalf("%d requests, want 60", len(starts))
	}
	// The start gate caps the times it records at 20 per 1.05 s (unit-tested
	// with a fake clock). What is measured here is a little later, the entry
	// of http.Client.Do; the 50 ms margin absorbs that delay, so the bound
	// asserted is the rate itself. This is a measurement under normal
	// scheduling, not a proof for every delay (ARCHITECTURE §7.2).
	got := maxInWindow(starts, time.Second)
	t.Logf("max HTTP starts in any 1s window at 20/s: %d", got)
	if got > 20 {
		t.Errorf("%d starts in a 1s window at 20/s", got)
	}
	perStart := ratelimit.StartWindow / 20
	if span := starts[len(starts)-1].at.Sub(starts[0].at); span < 59*perStart-20*time.Millisecond {
		t.Errorf("60 starts at 20 per %v took only %v", ratelimit.StartWindow, span)
	}
}

// SMS and e-mail each have their own pacer and start gate: running both at
// once doubles the combined rate, and a 429 storm on SMS does not slow
// e-mail down.
func TestDispatch_TwoChannelsAtOnceKeepSeparateLimits(t *testing.T) {
	e := newEnv(t, nil)
	e.addRule(`{"match":{"channel":"sms","nth_request_for_key":1},"action":"throttle_429"}`)
	const n, rate = 60, 20
	dt.Bulk(t, e.pool, e.campaign, "sms", n)
	dt.Bulk(t, e.pool, e.campaign, "email", n)
	rated := func(c *dispatch.Config) { c.RateLimit = rate }
	sms := e.dispatcher("sms", "sms", rated)
	mail := e.dispatcher("email", "email", rated)
	e.start(sms)
	e.start(mail)
	waitFor(t, 30*time.Second, "all sent", func() bool {
		return e.count(`SELECT count(*) FROM deliveries WHERE status = 'sent'`) == 2*n
	})

	var smsStarts, mailStarts []stamp
	for _, st := range e.rec.all() {
		if st.who == "sms" {
			smsStarts = append(smsStarts, st)
		} else {
			mailStarts = append(mailStarts, st)
		}
	}
	perChannel := []int{maxInWindow(smsStarts, time.Second), maxInWindow(mailStarts, time.Second)}
	both := maxInWindow(e.rec.all(), time.Second)
	mailSpan := mailStarts[len(mailStarts)-1].at.Sub(mailStarts[0].at)
	t.Logf("max per 1s: sms %d, email %d, both %d; email took %v", perChannel[0], perChannel[1], both, mailSpan)
	if perChannel[0] > rate || perChannel[1] > rate {
		t.Errorf("a channel exceeded its own limit: %v", perChannel)
	}
	if both <= rate {
		t.Errorf("both channels together stayed at %d: they share a limit", both)
	}
	// E-mail runs at its own full rate although every SMS got a 429 first.
	if want := time.Duration(n-1) * ratelimit.StartWindow / rate; mailSpan > want+time.Second {
		t.Errorf("e-mail took %v, want about %v: slowed down by SMS throttling", mailSpan, want)
	}
	if n := e.count(`SELECT count(*) FROM deliveries WHERE channel = 'sms' AND throttle_count = 1`); n != 60 {
		t.Errorf("sms rows throttled once: %d", n)
	}
}

// At the default 100 per channel against a provider whose sliding 1 s window
// also allows exactly 100, the margin must leave the provider nothing to
// throttle. Measured under normal scheduling; see ARCHITECTURE §7.2 for what
// this does not prove.
func TestDispatch_FullRateAgainstAnExactProviderLimitIsNotThrottled(t *testing.T) {
	e := newEnv(t, func(c *config.MockProvider) { c.RateLimit = 100 })
	dt.Bulk(t, e.pool, e.campaign, "sms", 300)
	e.start(e.dispatcher("w1", "sms", func(c *dispatch.Config) { c.RateLimit = 100; c.Concurrency = 32 }))
	waitFor(t, 20*time.Second, "all sent", func() bool {
		return e.count(`SELECT count(*) FROM deliveries WHERE status = 'sent'`) == 300
	})
	st := e.stats()
	got := maxInWindow(e.rec.all(), time.Second)
	t.Logf("provider window_throttled=%d, max client starts in 1s=%d", st.Totals.WindowThrottled, got)
	if st.Totals.WindowThrottled != 0 {
		t.Errorf("provider throttled %d requests", st.Totals.WindowThrottled)
	}
	if got > 100 {
		t.Errorf("%d starts in a 1s window", got)
	}
	if n := e.count(`SELECT count(*) FROM deliveries WHERE attempt_count = 1`); n != 300 {
		t.Errorf("%d of 300 sent on the first attempt", n)
	}
}

// Cancellation, a reserved request parked at the pacer and a shutdown, in a
// fixed order driven by a fake clock: the parked row must end
// cancelled / campaign_cancelled with its attempt taken back, and no request
// for it may start.
func TestDispatch_CancelWhileParkedAtThePacerThenShutdown(t *testing.T) {
	e := newEnv(t, nil)
	clock := ratelimit.NewFakeClock(time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC))
	first := dt.Delivery(t, e.pool, e.campaign, "sms", map[string]any{"next_attempt_at": time.Now().Add(-time.Hour)})
	parked := dt.Delivery(t, e.pool, e.campaign, "sms", map[string]any{"next_attempt_at": time.Now().Add(-time.Minute)})
	stop := e.start(e.dispatcher("w1", "sms", func(c *dispatch.Config) {
		c.Clock, c.RateLimit, c.Timings.HandoverGrace = clock, 1, 0
	}))
	waitFor(t, 5*time.Second, "first sent", func() bool { return dt.Get(t, e.pool, first).Status == "sent" })
	if !clock.BlockUntilWaiters(1, 5*time.Second) {
		t.Fatal("second request did not park at the pacer")
	}
	if r := dt.Get(t, e.pool, parked); r.Status != "in_flight" || r.Attempts != 1 {
		t.Fatalf("parked row: %+v", r)
	}
	if ok, err := delivery.CancelCampaign(context.Background(), e.pool, e.campaign); !ok || err != nil {
		t.Fatal(ok, err)
	}
	stop()

	r := dt.Get(t, e.pool, parked)
	if r.Status != "cancelled" || r.FinalReason != "campaign_cancelled" || r.Attempts != 0 || r.LeaseToken != "" {
		t.Errorf("parked row after cancel + shutdown: %+v", r)
	}
	if a := dt.Attempts(t, e.pool, parked); len(a) != 0 {
		t.Errorf("its attempt must be taken back: %+v", a)
	}
	starts := e.rec.all()
	if len(starts) != 1 || starts[0].key != first {
		t.Errorf("requests: %+v, want only the first delivery", starts)
	}
	if n := e.count(`SELECT count(*) FROM deliveries WHERE status NOT IN ('sent','failed','skipped','cancelled')`); n != 0 {
		t.Errorf("%d non-terminal rows", n)
	}
	e.checkAccounting()
}

func TestDispatch_ThrottlingHonoursRetryAfterAndRecovers(t *testing.T) {
	e := newEnv(t, nil)
	e.addRule(`{"match":{"nth_request_for_key":1},"action":"throttle_429"}`)
	dt.Bulk(t, e.pool, e.campaign, "sms", 5)
	e.start(e.dispatcher("w1", "sms", nil))
	waitFor(t, 15*time.Second, "all sent", func() bool {
		return e.count(`SELECT count(*) FROM deliveries WHERE status = 'sent'`) == 5
	})
	if n := e.count(`SELECT count(*) FROM deliveries WHERE attempt_count = 2 AND throttle_count = 1 AND error_count = 0`); n != 5 {
		t.Errorf("each delivery: one 429 then success; got %d of 5", n)
	}
	// Retry-After: 1 (provider) is longer than the backoff here, so it wins.
	if n := e.count(`
		SELECT count(*) FROM delivery_attempts a JOIN delivery_attempts b
		  ON a.delivery_id = b.delivery_id AND a.attempt_no = 1 AND b.attempt_no = 2
		WHERE b.started_at - a.finished_at >= interval '950 milliseconds'`); n != 5 {
		t.Errorf("only %d of 5 retries waited for Retry-After", n)
	}
	e.checkAccounting()
}

// ── ack loss ─────────────────────────────────────────────────────────────────

func TestDispatch_LostAcknowledgementIsRetriedWithTheSameKeyAndReplayed(t *testing.T) {
	e := newEnv(t, nil)
	e.addRule(`{"match":{"nth_request_for_key":1},"action":"drop_after_accept"}`)
	dt.Bulk(t, e.pool, e.campaign, "sms", 3)
	e.start(e.dispatcher("w1", "sms", nil))
	waitFor(t, 10*time.Second, "all sent", func() bool {
		return e.count(`SELECT count(*) FROM deliveries WHERE status = 'sent'`) == 3
	})
	rows, _ := e.pool.Query(context.Background(), `SELECT id::text FROM deliveries`)
	ids, _ := pgxCollect(rows)
	for _, id := range ids {
		r := dt.Get(t, e.pool, id)
		a := dt.Attempts(t, e.pool, id)
		if r.Attempts != 2 || r.Errors != 1 || len(a) != 2 || a[0].Outcome != "ambiguous" || a[1].Outcome != "replayed" {
			t.Errorf("%s: %+v %+v", id, r, a)
		}
	}
	st := e.stats()
	if st.Records.Accepted != 3 {
		t.Errorf("accepted %d, want 3 (one per delivery)", st.Records.Accepted)
	}
	e.checkAccounting()
}

func pgxCollect(rows interface {
	Next() bool
	Scan(...any) error
	Close()
}) ([]string, error) {
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

// ── lock ownership ───────────────────────────────────────────────────────────

func TestDispatch_OneOwnerPerChannelAndChannelsAreIndependent(t *testing.T) {
	e := newEnv(t, nil)
	a := e.dispatcher("A", "sms", nil)
	b := e.dispatcher("B", "sms", nil)
	mail := e.dispatcher("B", "email", nil)
	e.start(a)
	waitFor(t, 5*time.Second, "A owns sms", a.Owner)
	e.start(b)
	e.start(mail)
	waitFor(t, 5*time.Second, "B owns email", mail.Owner)
	for i := 0; i < 50; i++ {
		if a.Owner() == b.Owner() {
			t.Fatalf("sample %d: A=%v B=%v, want exactly one sms owner", i, a.Owner(), b.Owner())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if n := e.count(`SELECT count(*) FROM pg_stat_activity WHERE application_name IN ($1, $2)`,
		dispatch.ApplicationName("A", "sms"), dispatch.ApplicationName("B", "email")); n != 2 {
		t.Errorf("lock sessions visible by application_name: %d, want 2", n)
	}
}

// terminateLockSession kills the lock connection from the database side, as a
// database restart or an operator would. The previous owner process is alive
// and only learns of it through its heartbeat.
func (e *env) terminateLockSession(worker, channel string) {
	e.t.Helper()
	if n := e.count(`SELECT count(*) FROM (SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE application_name = $1) x`,
		dispatch.ApplicationName(worker, channel)); n != 1 {
		e.t.Fatalf("terminated %d lock sessions, want 1", n)
	}
}

func TestDispatch_LockLossStopsNewStartsAndTheNewOwnerWaitsOutTheHandoverGrace(t *testing.T) {
	e := newEnv(t, nil)
	const rows, rate = 250, 50
	dt.Bulk(t, e.pool, e.campaign, "sms", rows)
	rated := func(c *dispatch.Config) { c.RateLimit = rate }
	a := e.dispatcher("A", "sms", rated)
	b := e.dispatcher("B", "sms", rated)
	e.start(a)
	waitFor(t, 5*time.Second, "A sending", func() bool { return len(e.rec.of("A")) >= 30 })
	e.start(b)

	e.terminateLockSession("A", "sms")
	waitFor(t, 5*time.Second, "A notices", func() bool { return !a.Owner() })
	waitFor(t, 20*time.Second, "all sent", func() bool {
		return e.count(`SELECT count(*) FROM deliveries WHERE status = 'sent'`) == rows
	})

	aStarts, bStarts := e.rec.of("A"), e.rec.of("B")
	if len(bStarts) == 0 {
		t.Fatal("B never sent")
	}
	gap := bStarts[0].Sub(aStarts[len(aStarts)-1])
	t.Logf("A started %d, B started %d; gap between A's last and B's first start: %v", len(aStarts), len(bStarts), gap)
	if gap < margin/2 {
		t.Errorf("owners' starts only %v apart; the handover grace should keep them ≥ ~%v apart", gap, margin)
	}
	window := maxInWindow(e.rec.all(), time.Second)
	t.Logf("max starts in any 1s window across both owners: %d (rate %d)", window, rate)
	if window > rate {
		t.Errorf("%d starts in a 1s window across the handover, rate %d", window, rate)
	}
	if n := e.count(`SELECT count(*) FROM deliveries WHERE status IN ('leased','in_flight')`); n != 0 {
		t.Errorf("%d rows left leased or in flight", n)
	}
	if n := e.count(`SELECT count(*) FROM delivery_attempts WHERE finished_at IS NULL`); n != 0 {
		t.Errorf("%d attempts never recorded", n)
	}
	if st := e.stats(); st.Records.Accepted != rows {
		t.Errorf("accepted %d, want %d", st.Records.Accepted, rows)
	}
	e.checkAccounting()
}

// The lock-session fence without help: no handover grace, and the old
// owner's heartbeat effectively off. The old owner still stops, at its next
// transaction on the dead session, and starts at most the requests it had
// already reserved. What is left without the grace is exactly that handful.
func TestDispatch_LockSessionFenceStopsTheOldOwnerWithoutGraceOrHeartbeat(t *testing.T) {
	e := newEnv(t, nil)
	const rows, rate = 250, 50
	dt.Bulk(t, e.pool, e.campaign, "sms", rows)
	a := e.dispatcher("A", "sms", func(c *dispatch.Config) {
		c.RateLimit = rate
		c.Timings.HeartbeatInterval, c.Timings.HandoverGrace = time.Hour, 0
	})
	b := e.dispatcher("B", "sms", func(c *dispatch.Config) {
		c.RateLimit = rate
		c.Timings.LockRetry, c.Timings.HandoverGrace = 20*time.Millisecond, 0
	})
	e.start(a)
	waitFor(t, 5*time.Second, "A sending", func() bool { return len(e.rec.of("A")) >= 30 })
	e.start(b)

	e.terminateLockSession("A", "sms")
	waitFor(t, 5*time.Second, "A's session gone", func() bool {
		return e.count(`SELECT count(*) FROM pg_stat_activity WHERE application_name = $1`, dispatch.ApplicationName("A", "sms")) == 0
	})
	var dbGone time.Time
	if err := e.pool.QueryRow(context.Background(), `SELECT now()`).Scan(&dbGone); err != nil {
		t.Fatal(err)
	}
	gone := time.Now()
	waitFor(t, time.Second, "A notices without a heartbeat", func() bool { return !a.Owner() })
	waitFor(t, 20*time.Second, "all sent", func() bool {
		return e.count(`SELECT count(*) FROM deliveries WHERE status = 'sent'`) == rows
	})

	var after []string
	for _, st := range e.rec.all() {
		if st.who == "A" && st.at.After(gone) {
			after = append(after, st.key)
		}
	}
	t.Logf("A started %d requests after its session was gone (reserved before)", len(after))
	if len(after) > 3 {
		t.Errorf("A started %d requests after losing its session", len(after))
	}
	// No pre-send transaction of A began after the session was gone: every
	// attempt on a delivery A sent started before that.
	var aKeys []string
	for _, st := range e.rec.all() {
		if st.who == "A" {
			aKeys = append(aKeys, st.key)
		}
	}
	if n := e.count(`SELECT count(*) FROM delivery_attempts WHERE delivery_id = ANY($1::uuid[]) AND started_at > $2`, aKeys, dbGone); n != 0 {
		t.Errorf("%d attempts of A began after its session ended", n)
	}
	window := maxInWindow(e.rec.all(), time.Second)
	t.Logf("max starts in any 1s window across both owners without grace: %d (rate %d)", window, rate)
	if window > rate+len(after) {
		t.Errorf("window %d exceeds rate + the old owner's leftover starts", window)
	}
	if st := e.stats(); st.Records.Accepted != rows {
		t.Errorf("accepted %d, want %d", st.Records.Accepted, rows)
	}
	e.checkAccounting()
}

// After a lost lock, rows held by the old owner are back at once, not after
// the 30 s lease: unclaimed buffer rows by ReleaseLeases, a failed pre-send's
// row by ReleaseAfterFailedPreSend, a reserved one by Reservation.Undo.
func TestDispatch_AfterLockLossUnstartedRowsReturnWithoutWaitingForTheLease(t *testing.T) {
	e := newEnv(t, nil)
	dt.Bulk(t, e.pool, e.campaign, "sms", 100)
	a := e.dispatcher("A", "sms", func(c *dispatch.Config) {
		c.RateLimit = 20
		c.Policy.Lease = 30 * time.Second
		c.Timings.HeartbeatInterval, c.Timings.LockRetry, c.Timings.HandoverGrace = time.Hour, time.Hour, 0
	})
	e.start(a)
	waitFor(t, 5*time.Second, "A sending", func() bool { return len(e.rec.of("A")) >= 10 })
	e.terminateLockSession("A", "sms")
	waitFor(t, 2*time.Second, "A notices", func() bool { return !a.Owner() })
	waitFor(t, 2*time.Second, "rows handed back", func() bool {
		return e.count(`SELECT count(*) FROM deliveries WHERE status IN ('leased','in_flight')`) == 0
	})
	if n := e.count(`SELECT count(*) FROM delivery_attempts WHERE finished_at IS NULL`); n != 0 {
		t.Errorf("%d attempts left open", n)
	}
	sent := e.count(`SELECT count(*) FROM deliveries WHERE status = 'sent'`)
	back := e.count(`SELECT count(*) FROM deliveries WHERE status = 'pending' AND attempt_count = 0`)
	if sent+back != 100 || sent != len(e.rec.of("A")) {
		t.Errorf("sent %d + pending %d != 100, requests %d", sent, back, len(e.rec.of("A")))
	}
	e.checkAccounting()
}

// The lock session is shared by the heartbeat and the dispatch loop's
// transactions. With a heartbeat every 2 ms at full rate, the race detector
// and pgx would catch concurrent use, and a busy session must never be
// mistaken for a lost lock. The heartbeat timeout is the production 1 s: with
// 50 ms the check itself sometimes timed out under -race, and pgx closes a
// connection whose query is cancelled, which really does give up the lock.
func TestDispatch_HeartbeatAndTransactionsShareTheLockSessionSafely(t *testing.T) {
	e := newEnv(t, nil)
	dt.Bulk(t, e.pool, e.campaign, "sms", 200)
	logs := &syncBuffer{}
	d := e.dispatcher("w1", "sms", func(c *dispatch.Config) {
		c.Timings.HeartbeatInterval, c.Timings.HeartbeatTimeout, c.Timings.HandoverGrace = 2*time.Millisecond, time.Second, 0
		c.Logger = slog.New(slog.NewTextHandler(logs, nil))
	})
	e.start(d)
	lost := false
	waitFor(t, 15*time.Second, "all sent", func() bool {
		if !d.Owner() && e.count(`SELECT count(*) FROM deliveries WHERE status = 'sent'`) > 0 {
			lost = true
		}
		return e.count(`SELECT count(*) FROM deliveries WHERE status = 'sent'`) == 200
	})
	if lost || strings.Contains(logs.String(), "lock lost") {
		t.Errorf("a busy session was reported as a lost lock:\n%s", logs.String())
	}
	for _, bad := range []string{"conn busy", "level=ERROR"} {
		if strings.Contains(logs.String(), bad) {
			t.Errorf("log contains %q:\n%s", bad, logs.String())
		}
	}
}

type syncBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// ── shutdown ─────────────────────────────────────────────────────────────────

func TestDispatch_ShutdownRecordsStartedRequestsAndHandsBackOnlyOwnUnstartedLeases(t *testing.T) {
	e := newEnv(t, func(c *config.MockProvider) { c.LatencyMin, c.LatencyMax = 300*time.Millisecond, 300*time.Millisecond })
	dt.Bulk(t, e.pool, e.campaign, "sms", 40)
	foreign := dt.Delivery(t, e.pool, e.campaign, "sms", map[string]any{"status": "leased",
		"lease_token": "00000000-0000-0000-0000-0000000000ee", "locked_by": "other", "locked_until": time.Now().Add(time.Minute)})

	stop := e.start(e.dispatcher("w1", "sms", func(c *dispatch.Config) { c.Concurrency = 4 }))
	waitFor(t, 5*time.Second, "requests in flight", func() bool {
		return e.count(`SELECT count(*) FROM deliveries WHERE status = 'in_flight'`) >= 2
	})
	stop()

	if n := e.count(`SELECT count(*) FROM deliveries WHERE status = 'in_flight'`); n != 0 {
		t.Errorf("%d rows still in flight after shutdown: started requests must be recorded", n)
	}
	if n := e.count(`SELECT count(*) FROM deliveries WHERE locked_by = 'w1'`); n != 0 {
		t.Errorf("%d leases of w1 left behind", n)
	}
	if n := e.count(`SELECT count(*) FROM delivery_attempts WHERE finished_at IS NULL`); n != 0 {
		t.Errorf("%d attempts unrecorded", n)
	}
	sent := e.count(`SELECT count(*) FROM deliveries WHERE status = 'sent'`)
	pending := e.count(`SELECT count(*) FROM deliveries WHERE status = 'pending' AND attempt_count = 0`)
	if sent == 0 || sent+pending != 40 {
		t.Errorf("sent %d + untouched pending %d, want 40 with some sent", sent, pending)
	}
	if r := dt.Get(t, e.pool, foreign); r.Status != "leased" || r.LockedBy != "other" || r.LeaseToken != "00000000-0000-0000-0000-0000000000ee" {
		t.Errorf("another worker's lease was touched: %+v", r)
	}
	if st := e.stats(); st.Records.Accepted != sent {
		t.Errorf("provider accepted %d, recorded sent %d", st.Records.Accepted, sent)
	}
	e.checkAccounting()
}

// ── cancellation ─────────────────────────────────────────────────────────────

func TestDispatch_CancellationStopsUnstartedAndClosesAnUnansweredRequestAsUnknown(t *testing.T) {
	e := newEnv(t, func(c *config.MockProvider) { c.LatencyMin, c.LatencyMax = 300*time.Millisecond, 300*time.Millisecond })
	first := dt.Delivery(t, e.pool, e.campaign, "sms", map[string]any{"next_attempt_at": time.Now().Add(-time.Hour), "recipient": "+905550000001"})
	dt.Bulk(t, e.pool, e.campaign, "sms", 40)
	// The provider accepts the first message but never answers in time.
	e.addRule(`{"match":{"idempotency_key":"` + first + `"},"action":"drop_after_accept","delay":"3s"}`)
	e.maintenance()

	e.start(e.dispatcher("w1", "sms", func(c *dispatch.Config) { c.Concurrency = 4; c.SendTimeout = time.Second }))
	waitFor(t, 5*time.Second, "first in flight", func() bool { return dt.Get(t, e.pool, first).Status == "in_flight" })
	if ok, err := delivery.CancelCampaign(context.Background(), e.pool, e.campaign); !ok || err != nil {
		t.Fatal(ok, err)
	}
	waitFor(t, 5*time.Second, "no row in flight", func() bool {
		return e.count(`SELECT count(*) FROM deliveries WHERE status IN ('in_flight','leased','pending','retry_scheduled')`) == 0
	})
	requestsAtSettle := len(e.rec.all())
	time.Sleep(500 * time.Millisecond)

	if r := dt.Get(t, e.pool, first); r.Status != "cancelled" || r.FinalReason != "cancelled_outcome_unknown" || r.Attempts != 1 {
		t.Errorf("unanswered request of a cancelled campaign: %+v", r)
	}
	sent := e.count(`SELECT count(*) FROM deliveries WHERE status = 'sent'`)
	cancelledUnstarted := e.count(`SELECT count(*) FROM deliveries WHERE status = 'cancelled' AND final_reason = 'campaign_cancelled' AND attempt_count = 0`)
	if sent+cancelledUnstarted+1 != 41 {
		t.Errorf("sent %d + cancelled before start %d + unknown 1 != 41", sent, cancelledUnstarted)
	}
	if cancelledUnstarted < 30 {
		t.Errorf("only %d deliveries stopped before starting", cancelledUnstarted)
	}
	if got := len(e.rec.all()); got != requestsAtSettle || got != sent+1 {
		t.Errorf("requests: %d at settle, %d now, %d sent + 1 unknown: no request after cancellation", requestsAtSettle, got, sent)
	}
	// The unknown one really was accepted by the provider: that is why it is "unknown", not "cancelled".
	if st := e.stats(); st.Keys[first].Accepted != 1 || st.Records.Accepted != sent+1 {
		t.Errorf("provider: %+v accepted total %d", st.Keys[first], st.Records.Accepted)
	}
	if n := e.count(`SELECT count(*) FROM campaigns WHERE id = $1 AND status = 'cancelled'`, e.campaign); n != 1 {
		t.Error("the campaign must stay cancelled, not completed")
	}
	e.checkAccounting()
}

// ── observer ─────────────────────────────────────────────────────────────────

type obsRec struct {
	mu       sync.Mutex
	ticks    int
	held     []bool
	rates    []float64
	attempts map[string]int
	clamped  int
}

func (o *obsRec) Tick(string) { o.mu.Lock(); o.ticks++; o.mu.Unlock() }
func (o *obsRec) LockHeld(_ string, h bool) {
	o.mu.Lock()
	o.held = append(o.held, h)
	o.mu.Unlock()
}
func (o *obsRec) LimiterRate(_ string, r float64) {
	o.mu.Lock()
	o.rates = append(o.rates, r)
	o.mu.Unlock()
}
func (o *obsRec) Attempt(_, class string, latency time.Duration) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.attempts == nil {
		o.attempts = map[string]int{}
	}
	if latency < 0 {
		class = "negative-latency"
	}
	o.attempts[class]++
}
func (o *obsRec) RetryAfterClamped(string) { o.mu.Lock(); o.clamped++; o.mu.Unlock() }

func TestDispatch_ObserverSeesTicksLockThrottlingAndAttempts(t *testing.T) {
	e := newEnv(t, nil)
	e.addRule(`{"match":{"nth_request_for_key":1},"action":"throttle_429"}`)
	dt.Bulk(t, e.pool, e.campaign, "sms", 3)
	obs := &obsRec{}
	stop := e.start(e.dispatcher("w1", "sms", func(c *dispatch.Config) { c.Observer = obs }))
	waitFor(t, 15*time.Second, "all sent", func() bool {
		return e.count(`SELECT count(*) FROM deliveries WHERE status = 'sent'`) == 3
	})
	stop()

	obs.mu.Lock()
	defer obs.mu.Unlock()
	if obs.ticks == 0 {
		t.Error("no Tick: the readiness probe would see a dead loop")
	}
	if len(obs.held) < 2 || !obs.held[0] || obs.held[len(obs.held)-1] {
		t.Errorf("LockHeld = %v, want true first and false after shutdown", obs.held)
	}
	if len(obs.rates) == 0 {
		t.Error("no LimiterRate reported")
	}
	if obs.attempts["throttled"] != 3 || obs.attempts["sent"] != 3 {
		t.Errorf("attempts = %v, want 3 throttled then 3 sent", obs.attempts)
	}
	if obs.attempts["negative-latency"] != 0 {
		t.Errorf("negative latency reported: %v", obs.attempts)
	}
}
