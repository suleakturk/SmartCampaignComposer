//go:build integration

package dispatch

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"smartcampaigncomposer/internal/delivery"
	dt "smartcampaigncomposer/internal/delivery/deliverytest"
	"smartcampaigncomposer/internal/ratelimit"
	"smartcampaigncomposer/internal/store"
	"smartcampaigncomposer/internal/testutil/pgtest"
)

var testPolicy = delivery.Policy{MaxAttemptsTotal: 8, MaxErrorAttempts: 5, RetryBase: time.Second,
	RetryCap: time.Minute, RetryAfterMax: time.Minute, Lease: 30 * time.Second}

func bg() context.Context { return context.Background() }

func ownedAlways() bool { return true }

// lockedSession takes the sms lock for worker on a fresh database.
func lockedSession(t *testing.T) (string, *pgxpool.Pool, *session) {
	t.Helper()
	dbURL := pgtest.NewDatabase(t, store.DatabaseSCC)
	pool := pgtest.NewPool(t, dbURL)
	conn, err := tryLock(bg(), dbURL, "old", "sms")
	if err != nil || conn == nil {
		t.Fatalf("lock: %v %v", conn, err)
	}
	t.Cleanup(func() { _ = conn.Close(bg()) })
	return dbURL, pool, newSession(conn)
}

// terminate ends the session from the database side and waits until it is
// gone, so its lock is free.
func terminate(t *testing.T, pool *pgxpool.Pool, worker string) {
	t.Helper()
	name := ApplicationName(worker, "sms")
	if _, err := pool.Exec(bg(), `SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE application_name = $1`, name); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for dt.Count(t, pool, `SELECT count(*) FROM pg_stat_activity WHERE application_name = $1`, name) != 0 {
		if time.Now().After(deadline) {
			t.Fatal("session still alive")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func claimOne(t *testing.T, db delivery.DB, id string) delivery.Delivery {
	t.Helper()
	rows, err := delivery.Claim(bg(), db, "sms", "old", 10, testPolicy.Lease)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range rows {
		if d.ID == id {
			return d
		}
	}
	t.Fatalf("%s not claimed", id)
	return delivery.Delivery{}
}

func TestSession_OldOwnerCannotClaimOrPreSendAfterLosingTheLock(t *testing.T) {
	dbURL, pool, s := lockedSession(t)
	c := dt.Campaign(t, pool, "sending")
	id := dt.Delivery(t, pool, c, "sms", nil)
	other := dt.Delivery(t, pool, c, "sms", nil)
	d := claimOne(t, s, id)
	dt.Exec(t, pool, `UPDATE deliveries SET status = 'skipped', final_reason = 'consent_revoked', lease_token = NULL, locked_by = NULL, locked_until = NULL WHERE id = $1`, other)
	dt.Exec(t, pool, `UPDATE deliveries SET status = 'pending', lease_token = NULL, locked_by = NULL, locked_until = NULL, final_reason = NULL WHERE id = $1`, other)

	terminate(t, pool, "old")

	pre, err := delivery.PreSend(bg(), s, d, testPolicy, ownedAlways)
	if err == nil {
		t.Fatalf("pre-send on a dead lock session must fail, got %+v", pre)
	}
	if !s.closed() {
		t.Error("the session must report itself closed, so the dispatcher declares the lock lost")
	}
	if _, err := delivery.Claim(bg(), s, "sms", "old", 10, testPolicy.Lease); err == nil {
		t.Error("claim on a dead lock session must fail")
	}
	r := dt.Get(t, pool, id)
	if r.Status != "leased" || r.Attempts != 0 || len(dt.Attempts(t, pool, id)) != 0 {
		t.Errorf("nothing may be committed: %+v", r)
	}
	if r := dt.Get(t, pool, other); r.Status != "pending" {
		t.Errorf("claim must not have committed: %+v", r)
	}

	// The dispatcher's reaction to the failed pre-send returns the row at
	// once (through the pool), instead of after the 30 s lease.
	d2 := New(Config{Channel: "sms", WorkerID: "old", Pool: pool, RateLimit: 10, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	d2.releaseAfterFailedPreSend(bg(), d, err)
	if r := dt.Get(t, pool, id); r.Status != "pending" || r.LeaseToken != "" {
		t.Errorf("row not released: %+v", r)
	}

	// And another worker can take the lock now.
	conn, err := tryLock(bg(), dbURL, "new", "sms")
	if err != nil || conn == nil {
		t.Fatalf("new owner: %v %v", conn, err)
	}
	_ = conn.Close(bg())
}

// The narrowest window: the lock is lost after the pre-send's ownership check
// and before its commit. owned() still says yes; the commit on the dead
// session must fail all the same.
func TestSession_LockLostBetweenOwnershipCheckAndCommit(t *testing.T) {
	_, pool, s := lockedSession(t)
	c := dt.Campaign(t, pool, "sending")
	id := dt.Delivery(t, pool, c, "sms", nil)
	d := claimOne(t, s, id)

	owned := func() bool {
		terminate(t, pool, "old")
		return true // the dispatcher has not noticed yet
	}
	if pre, err := delivery.PreSend(bg(), s, d, testPolicy, owned); err == nil {
		t.Fatalf("pre-send committed on a session that lost its lock: %+v", pre)
	}
	if r := dt.Get(t, pool, id); r.Status != "leased" || r.Attempts != 0 || len(dt.Attempts(t, pool, id)) != 0 {
		t.Errorf("row: %+v", r)
	}
}

func TestSession_HeartbeatWaitsForATransactionAndDoesNotCallItALoss(t *testing.T) {
	_, pool, s := lockedSession(t)
	_ = pool
	tx, err := s.Begin(bg())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(bg(), `SELECT pg_sleep(0.1)`); err != nil {
		t.Fatal(err)
	}
	busy, err := s.heartbeat(bg(), "sms", 30*time.Millisecond)
	if !busy || err != nil {
		t.Errorf("heartbeat during a transaction: busy=%v err=%v", busy, err)
	}
	if err := tx.Commit(bg()); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(bg()); err == nil {
		t.Log("rollback after commit is a no-op error in pgx")
	}
	busy, err = s.heartbeat(bg(), "sms", time.Second)
	if busy || err != nil {
		t.Errorf("heartbeat after the transaction: busy=%v err=%v", busy, err)
	}
	terminate(t, pool, "old")
	if busy, err := s.heartbeat(bg(), "sms", time.Second); busy || err == nil {
		t.Error("heartbeat on a dead session must report the loss")
	}
}

type countingClient struct{ n atomic.Int32 }

func (c *countingClient) Do(*http.Request) (*http.Response, error) {
	c.n.Add(1)
	return nil, io.ErrUnexpectedEOF
}

// A reserved request waiting at the start gate is taken back, without any
// HTTP request, when the dispatcher stops or the reservation expires.
func TestLaunch_GateWaitEndsInATakeBackNotARequest(t *testing.T) {
	_, pool, _ := lockedSession(t)
	clock := ratelimit.NewFakeClock(time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC))
	client := &countingClient{}
	d := New(Config{Channel: "sms", WorkerID: "old", Pool: pool, ProviderBaseURL: "http://127.0.0.1:1",
		Policy: testPolicy, RateLimit: 1, Concurrency: 2, SendTimeout: time.Second, Clock: clock, HTTPClient: client,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if _, err := d.gate.Wait(bg(), time.Time{}); err != nil { // the gate is full for 1.05 s
		t.Fatal(err)
	}

	cases := []struct {
		name       string
		cancelled  bool
		stop       func(cancel context.CancelFunc)
		wantStatus string
	}{
		{"shutdown", false, func(cancel context.CancelFunc) { cancel() }, "pending"},
		{"shutdown after the campaign was cancelled", true, func(cancel context.CancelFunc) { cancel() }, "cancelled"},
		{"reservation expired", false, func(context.CancelFunc) { clock.Advance(500 * time.Millisecond) }, "pending"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := dt.Campaign(t, pool, "sending")
			id := dt.Delivery(t, pool, c, "sms", nil)
			row := claimOne(t, pool, id)
			pre, err := delivery.PreSend(bg(), pool, row, testPolicy, ownedAlways)
			if err != nil || !pre.Proceed {
				t.Fatal(pre, err)
			}
			if tc.cancelled {
				if ok, err := delivery.CancelCampaign(bg(), pool, c); !ok || err != nil {
					t.Fatal(ok, err)
				}
			}
			owned, cancel := context.WithCancel(bg())
			defer cancel()
			waiters := clock.Waiters()
			done := make(chan struct{})
			go func() {
				defer close(done)
				d.launch(owned, pre.Reservation, clock.Now().Add(400*time.Millisecond))
			}()
			if !clock.BlockUntilWaiters(waiters+1, 5*time.Second) {
				t.Fatal("launch did not park at the gate")
			}
			tc.stop(cancel)
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("launch did not return")
			}
			r := dt.Get(t, pool, id)
			if r.Status != tc.wantStatus || r.Attempts != 0 || len(dt.Attempts(t, pool, id)) != 0 {
				t.Errorf("row: %+v", r)
			}
			if pre.Reservation.Start() {
				t.Error("the reservation must be settled")
			}
		})
	}
	if n := client.n.Load(); n != 0 {
		t.Errorf("%d HTTP requests were made", n)
	}
}
