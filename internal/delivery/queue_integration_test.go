//go:build integration

package delivery_test

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"smartcampaigncomposer/internal/delivery"
	dt "smartcampaigncomposer/internal/delivery/deliverytest"
	"smartcampaigncomposer/internal/testutil/pgtest"
)

var pol = delivery.Policy{MaxAttemptsTotal: 8, MaxErrorAttempts: 5, RetryBase: time.Second,
	RetryCap: time.Minute, RetryAfterMax: 300 * time.Second, Lease: 30 * time.Second}

func ctx() context.Context { return context.Background() }

func full(n time.Duration) time.Duration { return n }

func always() bool { return true }

func claim(t *testing.T, pool *pgxpool.Pool, ch, worker string, batch int) []delivery.Delivery {
	t.Helper()
	ds, err := delivery.Claim(ctx(), pool, ch, worker, batch, pol.Lease)
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	return ds
}

func ids(ds []delivery.Delivery) []string {
	out := make([]string, len(ds))
	for i, d := range ds {
		out[i] = d.ID
	}
	sort.Strings(out)
	return out
}

func claimOnly(t *testing.T, pool *pgxpool.Pool, id string) delivery.Delivery {
	t.Helper()
	for _, d := range claim(t, pool, "sms", "w1", 100) {
		if d.ID == id {
			return d
		}
	}
	t.Fatalf("delivery %s was not claimed", id)
	return delivery.Delivery{}
}

// inFlight claims and pre-sends one delivery, returning it and its attempt.
func inFlight(t *testing.T, pool *pgxpool.Pool, id string) (delivery.Delivery, int) {
	t.Helper()
	d := claimOnly(t, pool, id)
	pre, err := delivery.PreSend(ctx(), pool, d, pol, always)
	if err != nil || !pre.Proceed {
		t.Fatalf("pre-send: %+v %v", pre, err)
	}
	return d, pre.AttemptNo
}

// ── claim ────────────────────────────────────────────────────────────────────

func TestClaim_TakesOnlyDueRowsOfSendingCampaignsOnTheChannel(t *testing.T) {
	pool := pgtest.NewMigratedPool(t)
	sending := dt.Campaign(t, pool, "sending")
	cancelled := dt.Campaign(t, pool, "cancelled")
	completed := dt.Campaign(t, pool, "completed")

	due := dt.Delivery(t, pool, sending, "sms", nil)
	retryDue := dt.Delivery(t, pool, sending, "sms", map[string]any{"status": "retry_scheduled", "attempt_count": 1, "error_count": 1})
	dt.Delivery(t, pool, sending, "sms", map[string]any{"next_attempt_at": time.Now().Add(time.Hour)})
	dt.Delivery(t, pool, sending, "sms", map[string]any{"status": "retry_scheduled", "attempt_count": 1, "error_count": 1, "next_attempt_at": time.Now().Add(time.Hour)})
	dt.Delivery(t, pool, sending, "email", nil)
	dt.Delivery(t, pool, cancelled, "sms", nil)
	dt.Delivery(t, pool, completed, "sms", nil)
	dt.Delivery(t, pool, sending, "sms", map[string]any{"status": "sent", "final_reason": "sent", "attempt_count": 1, "provider_message_id": "pm", "sent_at": time.Now()})
	dt.Delivery(t, pool, sending, "sms", map[string]any{"status": "leased", "lease_token": "00000000-0000-0000-0000-000000000001", "locked_by": "other", "locked_until": time.Now().Add(time.Minute)})
	dt.Delivery(t, pool, sending, "sms", map[string]any{"status": "in_flight", "attempt_count": 1, "lease_token": "00000000-0000-0000-0000-000000000002", "locked_by": "other", "locked_until": time.Now().Add(time.Minute)})

	got := claim(t, pool, "sms", "w1", 100)
	want := []string{due, retryDue}
	sort.Strings(want)
	if g := ids(got); len(g) != 2 || g[0] != want[0] || g[1] != want[1] {
		t.Fatalf("claimed %v, want %v", g, want)
	}
	for _, d := range got {
		r := dt.Get(t, pool, d.ID)
		if r.Status != "leased" || r.LockedBy != "w1" || r.LeaseToken != d.LeaseToken || r.LockedUntil == nil {
			t.Errorf("claimed row %+v", r)
		}
		if d.WasInFlight {
			t.Error("a pending row was not in flight")
		}
	}
	if again := claim(t, pool, "sms", "w2", 100); len(again) != 0 {
		t.Errorf("leased rows must not be claimed again while the lease runs: %v", ids(again))
	}
}

func TestClaim_RespectsBatchAndOrder(t *testing.T) {
	pool := pgtest.NewMigratedPool(t)
	c := dt.Campaign(t, pool, "sending")
	var want []string
	for i := 0; i < 5; i++ {
		id := dt.Delivery(t, pool, c, "sms", map[string]any{"next_attempt_at": time.Now().Add(-time.Duration(10-i) * time.Minute)})
		want = append(want, id)
	}
	got := claim(t, pool, "sms", "w1", 3)
	if len(got) != 3 {
		t.Fatalf("claimed %d, want 3", len(got))
	}
	for i := range got {
		if got[i].ID != want[i] {
			t.Errorf("position %d: %s, want the oldest due rows first", i, got[i].ID)
		}
	}
}

func TestClaim_ExpiredLeasedRowCostsNothing(t *testing.T) {
	pool := pgtest.NewMigratedPool(t)
	c := dt.Campaign(t, pool, "sending")
	id := dt.Delivery(t, pool, c, "sms", map[string]any{"status": "leased", "attempt_count": 2, "error_count": 1,
		"lease_token": "00000000-0000-0000-0000-000000000001", "locked_by": "dead", "locked_until": time.Now().Add(-time.Second)})

	d := claimOnly(t, pool, id)
	r := dt.Get(t, pool, id)
	if d.WasInFlight || r.Attempts != 2 || r.Errors != 1 || r.LockedBy != "w1" {
		t.Errorf("expired leased row must be re-leased without cost: %+v %+v", d, r)
	}
}

func TestClaim_ExpiredInFlightRowCountsAsAmbiguous(t *testing.T) {
	pool := pgtest.NewMigratedPool(t)
	c := dt.Campaign(t, pool, "sending")
	id := dt.Delivery(t, pool, c, "sms", nil)
	old, _ := inFlight(t, pool, id)
	dt.Exec(t, pool, `UPDATE deliveries SET locked_until = now() - interval '1 second' WHERE id = $1`, id) // the worker died

	d := claimOnly(t, pool, id)
	r := dt.Get(t, pool, id)
	if !d.WasInFlight || r.Attempts != 1 || r.Errors != 1 || r.LastErrorCode != "lease_expired" {
		t.Errorf("expired in-flight row: %+v %+v", d, r)
	}
	if d.LeaseToken == old.LeaseToken {
		t.Error("a re-claim must issue a new lease token")
	}
	if a := dt.Attempts(t, pool, id); len(a) != 1 || a[0].Outcome != "lease_expired" || !a[0].Finished {
		t.Errorf("the open attempt must be closed as lease_expired: %+v", a)
	}
}

func TestClaim_ConcurrentClaimersNeverShareARow(t *testing.T) {
	pool := pgtest.NewMigratedPool(t)
	c := dt.Campaign(t, pool, "sending")
	dt.Bulk(t, pool, c, "sms", 300)

	var mu sync.Mutex
	seen := map[string]string{}
	var wg sync.WaitGroup
	for w := 0; w < 6; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			worker := string(rune('a' + w))
			for {
				ds, err := delivery.Claim(ctx(), pool, "sms", worker, 17, pol.Lease)
				if err != nil {
					t.Error(err)
					return
				}
				if len(ds) == 0 {
					return
				}
				mu.Lock()
				for _, d := range ds {
					if prev, dup := seen[d.ID]; dup {
						t.Errorf("row %s claimed by %s and %s", d.ID, prev, worker)
					}
					seen[d.ID] = worker
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if len(seen) != 300 {
		t.Errorf("claimed %d distinct rows, want 300", len(seen))
	}
}

// ── pre-send ─────────────────────────────────────────────────────────────────

func TestPreSend_AllBranches(t *testing.T) {
	pool := pgtest.NewMigratedPool(t)
	sending := dt.Campaign(t, pool, "sending")

	tests := []struct {
		name    string
		set     map[string]any
		consent string // sms consent of the user
		mutate  string // SQL applied after the claim, $1 = delivery id
		owned   bool
		status  string // expected status after
		reason  string
		lost    bool
		proceed bool
	}{
		{name: "proceed", consent: "granted", owned: true, status: "in_flight", proceed: true},
		{name: "consent revoked", consent: "revoked", owned: true, status: "skipped", reason: "consent_revoked"},
		{name: "consent missing", consent: "", owned: true, status: "skipped", reason: "consent_revoked"},
		{name: "consent revoked after claim", consent: "granted", owned: true,
			mutate: `UPDATE user_consents SET status = 'revoked' WHERE user_id = (SELECT user_id FROM deliveries WHERE id = $1)`,
			status: "skipped", reason: "consent_revoked"},
		{name: "campaign cancelled after claim (bypassing CancelCampaign)", consent: "revoked", owned: true,
			mutate: `UPDATE campaigns SET status = 'cancelled', cancelled_at = now() WHERE id = (SELECT campaign_id FROM deliveries WHERE id = $1)`,
			status: "cancelled", reason: "campaign_cancelled"},
		{name: "attempt budget used up", consent: "granted", owned: true, set: map[string]any{"attempt_count": 8, "error_count": 4, "status": "retry_scheduled"}, status: "failed", reason: "attempts_exhausted"},
		{name: "error budget used up", consent: "granted", owned: true, set: map[string]any{"attempt_count": 5, "error_count": 5, "status": "retry_scheduled"}, status: "failed", reason: "retries_exhausted"},
		{name: "deadline passed", consent: "granted", owned: true, set: map[string]any{"deadline_at": time.Now().Add(-time.Second)}, status: "failed", reason: "retry_deadline_exceeded"},
		{name: "lease taken over", consent: "granted", owned: true,
			mutate: `UPDATE deliveries SET lease_token = gen_random_uuid(), locked_by = 'other' WHERE id = $1`, status: "leased", lost: true},
		{name: "cancelled by CancelCampaign", consent: "granted", owned: true, mutate: "cancel", status: "cancelled", reason: "campaign_cancelled", lost: true},
		{name: "lock lost before commit", consent: "granted", owned: false, status: "leased", lost: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := sending
			if tt.mutate != "" {
				c = dt.Campaign(t, pool, "sending") // a campaign of its own
			}
			userID := dt.User(t, pool, tt.consent, "granted")
			set := map[string]any{"user_id": userID}
			for k, v := range tt.set {
				set[k] = v
			}
			id := dt.Delivery(t, pool, c, "sms", set)
			d := claimOnly(t, pool, id)
			before := dt.Get(t, pool, id)
			switch tt.mutate {
			case "":
			case "cancel":
				if ok, err := delivery.CancelCampaign(ctx(), pool, c); !ok || err != nil {
					t.Fatalf("cancel: %v %v", ok, err)
				}
			default:
				dt.Exec(t, pool, tt.mutate, id)
			}

			pre, err := delivery.PreSend(ctx(), pool, d, pol, func() bool { return tt.owned })
			if err != nil {
				t.Fatal(err)
			}
			if pre.Lost != tt.lost || pre.Proceed != tt.proceed || pre.FinalReason != map[bool]string{true: "", false: tt.reason}[tt.lost] {
				t.Errorf("outcome %+v", pre)
			}
			r := dt.Get(t, pool, id)
			if r.Status != tt.status || r.FinalReason != tt.reason {
				t.Errorf("row %s/%s, want %s/%s", r.Status, r.FinalReason, tt.status, tt.reason)
			}
			atts := dt.Attempts(t, pool, id)
			if tt.proceed {
				if r.Attempts != before.Attempts+1 || pre.AttemptNo != r.Attempts || len(atts) != 1 || atts[0].Finished {
					t.Errorf("proceed must count the attempt and open its record: %+v %+v %+v", pre, r, atts)
				}
				if !r.LockedUntil.After(time.Now().Add(pol.Lease - 5*time.Second)) {
					t.Error("pre-send must extend the lease for the request")
				}
			} else {
				if r.Attempts != before.Attempts || len(atts) != 0 {
					t.Errorf("no attempt may be counted or recorded: %+v %+v", r, atts)
				}
			}
			if !tt.proceed && !tt.lost && (r.LeaseToken != "" || r.LockedBy != "") {
				t.Error("a closed row must release its lease")
			}
		})
	}
}

// ── result transaction ───────────────────────────────────────────────────────

func TestFinish_Outcomes(t *testing.T) {
	pool := pgtest.NewMigratedPool(t)
	tests := []struct {
		name       string
		set        map[string]any
		r          delivery.Result
		cancel     bool
		status     string
		reason     string
		errors     int
		throttles  int
		providerID string
	}{
		{name: "sent", r: delivery.Result{Class: delivery.ClassSent, HTTPStatus: 200, ProviderMessageID: "pm_1"}, status: "sent", reason: "sent", providerID: "pm_1"},
		{name: "replayed", r: delivery.Result{Class: delivery.ClassReplayed, HTTPStatus: 200, ProviderMessageID: "pm_2"}, status: "sent", reason: "sent", providerID: "pm_2"},
		{name: "rejected", r: delivery.Result{Class: delivery.ClassPermanent, HTTPStatus: 400, ErrorCode: "http_400"}, status: "failed", reason: "rejected"},
		{name: "throttled", r: delivery.Result{Class: delivery.ClassThrottled, HTTPStatus: 429, ErrorCode: "http_429", RetryAfter: 7 * time.Second, HasRetryAfter: true}, status: "retry_scheduled", throttles: 1},
		{name: "5xx", r: delivery.Result{Class: delivery.ClassRetryable, HTTPStatus: 503, ErrorCode: "http_503"}, status: "retry_scheduled", errors: 1},
		{name: "timeout", r: delivery.Result{Class: delivery.ClassAmbiguous, ErrorCode: "timeout"}, status: "retry_scheduled", errors: 1},
		{name: "8th attempt fails", set: map[string]any{"status": "retry_scheduled", "attempt_count": 7, "error_count": 3, "throttle_count": 3},
			r: delivery.Result{Class: delivery.ClassRetryable, HTTPStatus: 500}, status: "failed", reason: "attempts_exhausted", errors: 4, throttles: 3},
		{name: "8th attempt throttled", set: map[string]any{"status": "retry_scheduled", "attempt_count": 7, "throttle_count": 7},
			r: delivery.Result{Class: delivery.ClassThrottled, HTTPStatus: 429}, status: "failed", reason: "throttle_exhausted", throttles: 8},
		{name: "5th error", set: map[string]any{"status": "retry_scheduled", "attempt_count": 4, "error_count": 4},
			r: delivery.Result{Class: delivery.ClassAmbiguous}, status: "failed", reason: "retries_exhausted", errors: 5},
		{name: "deadline too close for a retry", set: map[string]any{"deadline_at": time.Now().Add(3 * time.Second)},
			r: delivery.Result{Class: delivery.ClassThrottled, HTTPStatus: 429, RetryAfter: time.Minute, HasRetryAfter: true}, status: "failed", reason: "retry_deadline_exceeded", throttles: 1},
		{name: "cancelled, 5xx", cancel: true, r: delivery.Result{Class: delivery.ClassRetryable, HTTPStatus: 503}, status: "cancelled", reason: "campaign_cancelled", errors: 1},
		{name: "cancelled, timeout", cancel: true, r: delivery.Result{Class: delivery.ClassAmbiguous}, status: "cancelled", reason: "cancelled_outcome_unknown", errors: 1},
		{name: "cancelled, sent", cancel: true, r: delivery.Result{Class: delivery.ClassSent, HTTPStatus: 200, ProviderMessageID: "pm_3"}, status: "sent", reason: "sent", providerID: "pm_3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := dt.Campaign(t, pool, "sending")
			id := dt.Delivery(t, pool, c, "sms", tt.set)
			d, attempt := inFlight(t, pool, id)
			if tt.cancel {
				if ok, err := delivery.CancelCampaign(ctx(), pool, c); !ok || err != nil {
					t.Fatal(ok, err)
				}
				if r := dt.Get(t, pool, id); r.Status != "in_flight" {
					t.Fatalf("cancellation must leave an in-flight row alone, got %s", r.Status)
				}
			}
			before := time.Now()
			out, err := delivery.Finish(ctx(), pool, d, attempt, tt.r, pol, full)
			if err != nil || out.Lost {
				t.Fatalf("finish: %+v %v", out, err)
			}
			r := dt.Get(t, pool, id)
			if r.Status != tt.status || r.FinalReason != tt.reason || r.Errors != tt.errors || r.Throttles != tt.throttles || r.ProviderID != tt.providerID {
				t.Errorf("row %+v", r)
			}
			if r.LeaseToken != "" || r.LockedBy != "" || r.LockedUntil != nil {
				t.Error("the result transaction must release the lease")
			}
			if tt.status == "sent" && r.SentAt == nil {
				t.Error("sent_at missing")
			}
			if tt.status == "retry_scheduled" && !r.NextAttemptAt.After(before) {
				t.Errorf("next attempt %v must be in the future", r.NextAttemptAt)
			}
			if tt.name == "throttled" && r.NextAttemptAt.Sub(before) < 6*time.Second {
				t.Errorf("Retry-After of 7s ignored: next in %v", r.NextAttemptAt.Sub(before))
			}
			a := dt.Attempts(t, pool, id)
			if len(a) != 1 || a[0].Outcome != string(tt.r.Class) || !a[0].Finished {
				t.Errorf("attempt record %+v", a)
			}
		})
	}
}

func TestFinish_StaleOwnerCannotOverwriteTheNewOwner(t *testing.T) {
	pool := pgtest.NewMigratedPool(t)
	c := dt.Campaign(t, pool, "sending")
	id := dt.Delivery(t, pool, c, "sms", nil)
	stale, staleAttempt := inFlight(t, pool, id)

	// The lease runs out (the old dispatcher stalled) and a new owner takes
	// the row over and finishes it.
	dt.Exec(t, pool, `UPDATE deliveries SET locked_until = now() - interval '1 second' WHERE id = $1`, id)
	fresh := claimOnly(t, pool, id)
	pre, err := delivery.PreSend(ctx(), pool, fresh, pol, always)
	if err != nil || !pre.Proceed || pre.AttemptNo != 2 {
		t.Fatalf("new owner pre-send: %+v %v", pre, err)
	}
	if _, err := delivery.Finish(ctx(), pool, fresh, pre.AttemptNo, delivery.Result{Class: delivery.ClassReplayed, HTTPStatus: 200, ProviderMessageID: "pm_new"}, pol, full); err != nil {
		t.Fatal(err)
	}
	afterNew := fmt.Sprintf("%+v", dt.Get(t, pool, id))
	snapshot := func() string { return fmt.Sprintf("%+v", dt.Get(t, pool, id)) }

	// The stale owner's response finally arrives.
	out, err := delivery.Finish(ctx(), pool, stale, staleAttempt, delivery.Result{Class: delivery.ClassRetryable, HTTPStatus: 503}, pol, full)
	if err != nil || !out.Lost {
		t.Fatalf("stale finish must report the lease as lost: %+v %v", out, err)
	}
	if got := snapshot(); got != afterNew {
		t.Errorf("stale owner changed the row:\n before %+v\n after  %+v", afterNew, got)
	}
	a := dt.Attempts(t, pool, id)
	if len(a) != 2 || a[0].Outcome != "lease_expired" || a[1].Outcome != "replayed" {
		t.Errorf("attempts %+v: the stale attempt stays lease_expired", a)
	}

	// And a stale pre-send with the old token cannot start anything.
	if pre, _ := delivery.PreSend(ctx(), pool, stale, pol, always); !pre.Lost {
		t.Errorf("stale pre-send: %+v", pre)
	}
	if out, err := delivery.ReleaseAfterFailedPreSend(ctx(), pool, stale); out.Done || err != nil || snapshot() != afterNew {
		t.Errorf("a stale take-back must not touch the row (%+v err=%v)", out, err)
	}
}

func TestFinish_LostLeaseStillRecordsTheAttemptWhenOpen(t *testing.T) {
	pool := pgtest.NewMigratedPool(t)
	c := dt.Campaign(t, pool, "sending")
	id := dt.Delivery(t, pool, c, "sms", nil)
	d, attempt := inFlight(t, pool, id)
	// Something else moved the row on without closing the attempt record.
	dt.Exec(t, pool, `UPDATE deliveries SET status = 'failed', final_reason = 'retry_deadline_exceeded', lease_token = NULL, locked_by = NULL, locked_until = NULL WHERE id = $1`, id)

	out, err := delivery.Finish(ctx(), pool, d, attempt, delivery.Result{Class: delivery.ClassSent, HTTPStatus: 200, ProviderMessageID: "pm"}, pol, full)
	if err != nil || !out.Lost {
		t.Fatalf("%+v %v", out, err)
	}
	if r := dt.Get(t, pool, id); r.Status != "failed" {
		t.Errorf("row changed: %+v", r)
	}
	if a := dt.Attempts(t, pool, id); a[0].Outcome != "sent" || !a[0].Finished {
		t.Errorf("the real result must still be recorded on the attempt: %+v", a)
	}
}

// ── attempt_count semantics (D-17) ───────────────────────────────────────────

func TestAttemptCountSemantics(t *testing.T) {
	pool := pgtest.NewMigratedPool(t)
	c := dt.Campaign(t, pool, "sending")
	id := dt.Delivery(t, pool, c, "sms", nil)

	// Claimed, lease expires before pre-send: nothing counted, three times over.
	for i := 0; i < 3; i++ {
		claimOnly(t, pool, id)
		dt.Exec(t, pool, `UPDATE deliveries SET locked_until = now() - interval '1 second' WHERE id = $1`, id)
	}
	if r := dt.Get(t, pool, id); r.Attempts != 0 || r.Errors != 0 {
		t.Fatalf("leases that never started an attempt cost %+v", r)
	}

	// Pre-send committed, then the worker died before (or during) HTTP.
	inFlight(t, pool, id)
	if r := dt.Get(t, pool, id); r.Attempts != 1 {
		t.Fatalf("pre-send commit must count the attempt: %+v", r)
	}
	dt.Exec(t, pool, `UPDATE deliveries SET locked_until = now() - interval '1 second' WHERE id = $1`, id)
	claimOnly(t, pool, id)
	if r := dt.Get(t, pool, id); r.Attempts != 1 || r.Errors != 1 {
		t.Errorf("crash after pre-send: attempt stays counted and is ambiguous: %+v", r)
	}
}

// ── shutdown hand-back ───────────────────────────────────────────────────────

func TestReleaseLeases_TouchesOnlyOwnUnstartedLeases(t *testing.T) {
	pool := pgtest.NewMigratedPool(t)
	c := dt.Campaign(t, pool, "sending")
	mine := dt.Delivery(t, pool, c, "sms", nil)
	started := dt.Delivery(t, pool, c, "sms", nil)
	cancelledLater := dt.Delivery(t, pool, c, "email", nil)
	others := dt.Delivery(t, pool, c, "sms", map[string]any{"status": "leased", "lease_token": "00000000-0000-0000-0000-0000000000aa",
		"locked_by": "other", "locked_until": time.Now().Add(time.Minute)})

	held := claim(t, pool, "sms", "w1", 10)
	heldMail := claim(t, pool, "email", "w1", 10)
	var startedD delivery.Delivery
	for _, d := range held {
		if d.ID == started {
			startedD = d
		}
	}
	if pre, err := delivery.PreSend(ctx(), pool, startedD, pol, always); err != nil || !pre.Proceed {
		t.Fatal(pre, err)
	}
	dt.Exec(t, pool, `UPDATE deliveries SET status = 'cancelled', final_reason = 'campaign_cancelled', lease_token = NULL, locked_by = NULL, locked_until = NULL WHERE id = $1`, cancelledLater)
	// A stale copy of another worker's row, with a token that is not current.
	stale := delivery.Delivery{ID: others, LeaseToken: "00000000-0000-0000-0000-0000000000bb"}

	n, err := delivery.ReleaseLeases(ctx(), pool, append(append(held, heldMail...), stale))
	if err != nil || n != 1 {
		t.Fatalf("released %d (%v), want only the one unstarted own lease", n, err)
	}
	if r := dt.Get(t, pool, mine); r.Status != "pending" || r.LeaseToken != "" || r.Attempts != 0 {
		t.Errorf("own unstarted lease: %+v", r)
	}
	if r := dt.Get(t, pool, started); r.Status != "in_flight" {
		t.Errorf("a started attempt must not be handed back: %+v", r)
	}
	if r := dt.Get(t, pool, cancelledLater); r.Status != "cancelled" {
		t.Errorf("a cancelled row must stay cancelled: %+v", r)
	}
	if r := dt.Get(t, pool, others); r.Status != "leased" || r.LockedBy != "other" {
		t.Errorf("another worker's lease was touched: %+v", r)
	}
}

// ── deadline sweeper ─────────────────────────────────────────────────────────

func TestSweepDeadlines(t *testing.T) {
	pool := pgtest.NewMigratedPool(t)
	c := dt.Campaign(t, pool, "sending")
	past := time.Now().Add(-time.Minute)
	lease := map[string]any{"lease_token": "00000000-0000-0000-0000-0000000000cc", "locked_by": "x"}
	with := func(m map[string]any, extra map[string]any) map[string]any {
		out := map[string]any{}
		for k, v := range m {
			out[k] = v
		}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	cases := map[string]struct {
		set    map[string]any
		failed bool
	}{
		"pending, never attempted": {map[string]any{"deadline_at": past}, true},
		"retry scheduled":          {map[string]any{"deadline_at": past, "status": "retry_scheduled", "attempt_count": 2, "throttle_count": 2}, true},
		"leased, lease expired":    {with(lease, map[string]any{"deadline_at": past, "status": "leased", "locked_until": past}), true},
		"leased, lease running":    {with(lease, map[string]any{"deadline_at": past, "status": "leased", "locked_until": time.Now().Add(time.Minute)}), false},
		"in flight, past deadline": {with(lease, map[string]any{"deadline_at": past, "status": "in_flight", "attempt_count": 1, "locked_until": past}), false},
		"pending, deadline ahead":  {nil, false},
	}
	idsByName := map[string]string{}
	for name, cs := range cases {
		idsByName[name] = dt.Delivery(t, pool, c, "sms", cs.set)
	}
	n, err := delivery.SweepDeadlines(ctx(), pool)
	if err != nil || n != 3 {
		t.Fatalf("swept %d (%v), want 3", n, err)
	}
	for name, cs := range cases {
		r := dt.Get(t, pool, idsByName[name])
		if (r.Status == "failed" && r.FinalReason == "retry_deadline_exceeded") != cs.failed {
			t.Errorf("%s: %+v", name, r)
		}
		if cs.failed && r.LeaseToken != "" {
			t.Errorf("%s: lease not released", name)
		}
	}
	if never := dt.Count(t, pool, `SELECT count(*) FROM deliveries WHERE final_reason = 'retry_deadline_exceeded' AND attempt_count = 0`); never != 2 {
		t.Errorf("never-attempted deadline failures = %d, want 2 (pending + leased)", never)
	}
}

// ── finisher and cancellation ────────────────────────────────────────────────

func TestFinishCampaigns(t *testing.T) {
	pool := pgtest.NewMigratedPool(t)
	done := dt.Campaign(t, pool, "sending")
	dt.Delivery(t, pool, done, "sms", map[string]any{"status": "sent", "final_reason": "sent", "attempt_count": 1, "provider_message_id": "pm", "sent_at": time.Now()})
	dt.Delivery(t, pool, done, "email", map[string]any{"status": "skipped", "final_reason": "consent_revoked"})
	busy := dt.Campaign(t, pool, "sending")
	dt.Delivery(t, pool, busy, "sms", map[string]any{"status": "retry_scheduled", "attempt_count": 1, "error_count": 1})

	cancelled := dt.Campaign(t, pool, "sending")
	deadID := dt.Delivery(t, pool, cancelled, "sms", nil)
	liveID := dt.Delivery(t, pool, cancelled, "email", nil)
	inFlight(t, pool, deadID)
	live := claim(t, pool, "email", "w1", 10)[0]
	if pre, _ := delivery.PreSend(ctx(), pool, live, pol, always); !pre.Proceed {
		t.Fatal("pre-send")
	}
	if ok, err := delivery.CancelCampaign(ctx(), pool, cancelled); !ok || err != nil {
		t.Fatal(ok, err)
	}
	dt.Exec(t, pool, `UPDATE deliveries SET locked_until = now() - interval '1 second' WHERE id = $1`, deadID) // its worker died

	unknown, completed, err := delivery.FinishCampaigns(ctx(), pool)
	if err != nil {
		t.Fatal(err)
	}
	if unknown != 1 || len(completed) != 1 || completed[0] != done {
		t.Fatalf("unknown=%d completed=%v", unknown, completed)
	}
	if r := dt.Get(t, pool, deadID); r.Status != "cancelled" || r.FinalReason != "cancelled_outcome_unknown" || r.LeaseToken != "" {
		t.Errorf("dead in-flight row of a cancelled campaign: %+v", r)
	}
	if a := dt.Attempts(t, pool, deadID); a[0].Outcome != "lease_expired" || !a[0].Finished {
		t.Errorf("its attempt: %+v", a)
	}
	if r := dt.Get(t, pool, liveID); r.Status != "in_flight" {
		t.Errorf("a live in-flight row must wait for its result: %+v", r)
	}
	if got := dt.Count(t, pool, `SELECT count(*) FROM campaigns WHERE id = $1 AND status = 'completed' AND completed_at IS NOT NULL`, done); got != 1 {
		t.Error("finished campaign not completed")
	}
	if got := dt.Count(t, pool, `SELECT count(*) FROM campaigns WHERE id = $1 AND status = 'cancelled'`, cancelled); got != 1 {
		t.Error("a cancelled campaign stays cancelled")
	}
	// The cancelled campaign is never claimed again, so nothing retries the unknown row.
	if got := claim(t, pool, "sms", "w2", 10); len(got) != 0 {
		t.Errorf("claimed %v from a cancelled campaign", ids(got))
	}
	// Idempotent.
	if unknown, completed, _ := delivery.FinishCampaigns(ctx(), pool); unknown != 0 || len(completed) != 0 {
		t.Errorf("second run changed things: %d %v", unknown, completed)
	}
}

func TestCancelCampaign(t *testing.T) {
	pool := pgtest.NewMigratedPool(t)
	c := dt.Campaign(t, pool, "sending")
	pending := dt.Delivery(t, pool, c, "sms", nil)
	retry := dt.Delivery(t, pool, c, "sms", map[string]any{"status": "retry_scheduled", "attempt_count": 1, "error_count": 1, "next_attempt_at": time.Now().Add(time.Hour)})
	leasedID := dt.Delivery(t, pool, c, "email", nil)
	flying := dt.Delivery(t, pool, c, "sms", map[string]any{"next_attempt_at": time.Now().Add(-time.Hour)})
	sent := dt.Delivery(t, pool, c, "sms", map[string]any{"status": "sent", "final_reason": "sent", "attempt_count": 1, "provider_message_id": "pm", "sent_at": time.Now()})

	leased := claim(t, pool, "email", "w1", 10)[0]
	fd, fAttempt := inFlight(t, pool, flying)
	_ = dt.Get(t, pool, pending)

	ok, err := delivery.CancelCampaign(ctx(), pool, c)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	for _, id := range []string{pending, retry, leasedID} {
		if r := dt.Get(t, pool, id); r.Status != "cancelled" || r.FinalReason != "campaign_cancelled" || r.LeaseToken != "" {
			t.Errorf("unstarted delivery %s: %+v", id, r)
		}
	}
	if r := dt.Get(t, pool, flying); r.Status != "in_flight" {
		t.Errorf("in-flight row: %+v", r)
	}
	if r := dt.Get(t, pool, sent); r.Status != "sent" {
		t.Errorf("sent row: %+v", r)
	}
	// The sender holding the leased row finds nothing: no request.
	if pre, _ := delivery.PreSend(ctx(), pool, leased, pol, always); !pre.Lost {
		t.Errorf("pre-send after cancel: %+v", pre)
	}
	// The in-flight one gets its real answer recorded; no retry.
	if out, _ := delivery.Finish(ctx(), pool, fd, fAttempt, delivery.Result{Class: delivery.ClassRetryable, HTTPStatus: 503}, pol, full); out.Decision.Status != "cancelled" {
		t.Errorf("in-flight result after cancel: %+v", out)
	}
	if got := dt.Count(t, pool, `SELECT count(*) FROM campaigns WHERE id = $1 AND status = 'cancelled' AND cancelled_at IS NOT NULL`, c); got != 1 {
		t.Error("campaign not cancelled")
	}
	if again, err := delivery.CancelCampaign(ctx(), pool, c); again || err != nil {
		t.Errorf("second cancel: %v %v", again, err)
	}
	completed := dt.Campaign(t, pool, "completed")
	if ok, _ := delivery.CancelCampaign(ctx(), pool, completed); ok {
		t.Error("a completed campaign cannot be cancelled")
	}
}
