//go:build integration

package delivery_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"smartcampaigncomposer/internal/delivery"
	dt "smartcampaigncomposer/internal/delivery/deliverytest"
	"smartcampaigncomposer/internal/testutil/pgtest"
)

// reserve claims and pre-sends one delivery and returns its reservation.
func reserve(t *testing.T, pool *pgxpool.Pool, id string) *delivery.Reservation {
	t.Helper()
	d := claimOnly(t, pool, id)
	pre, err := delivery.PreSend(ctx(), pool, d, pol, always)
	if err != nil || !pre.Proceed || pre.Reservation == nil || pre.Reservation.AttemptNo != pre.AttemptNo {
		t.Fatalf("pre-send: %+v %v", pre, err)
	}
	return pre.Reservation
}

func TestReservationUndo_TakesBackAnAttemptThatNeverStarted(t *testing.T) {
	pool := pgtest.NewMigratedPool(t)
	c := dt.Campaign(t, pool, "sending")
	// Created one at a time: the claim helper claims every due row.
	for _, tc := range []struct {
		set          map[string]any
		wantStatus   string
		wantAttempts int
	}{
		{nil, "pending", 0},
		{map[string]any{"status": "retry_scheduled", "attempt_count": 1, "error_count": 1}, "retry_scheduled", 1},
	} {
		id := dt.Delivery(t, pool, c, "sms", tc.set)
		res := reserve(t, pool, id)
		if a := dt.Attempts(t, pool, id); len(a) != 1 {
			t.Fatalf("the reservation's attempt record: %+v", a)
		}
		out, err := res.Undo(ctx(), pool)
		if err != nil || !out.Done || out.Status != tc.wantStatus {
			t.Fatalf("%s: %+v %v", tc.wantStatus, out, err)
		}
		r := dt.Get(t, pool, id)
		if r.Status != tc.wantStatus || r.Attempts != tc.wantAttempts || r.FinalReason != "" || r.LeaseToken != "" || r.LockedBy != "" {
			t.Errorf("reverted row: %+v", r)
		}
		if a := dt.Attempts(t, pool, id); len(a) != 0 {
			t.Errorf("the reserved attempt record must be gone: %+v", a)
		}
		// Single use: a second Undo and a late Start are both refused.
		if _, err := res.Undo(ctx(), pool); !errors.Is(err, delivery.ErrAlreadyUndone) {
			t.Errorf("second undo: %v", err)
		}
		if res.Start() {
			t.Error("Start after Undo must fail")
		}
		// Claimable again at once, and not counted as ambiguous.
		again := claimOnly(t, pool, id)
		if again.WasInFlight || dt.Get(t, pool, id).Errors != r.Errors {
			t.Error("an undone pre-send must not count as an ambiguous attempt")
		}
	}
}

// The race the review found: the campaign is cancelled while a reserved
// request waits for the pacer (in_flight rows are left to their attempt), and
// then shutdown takes the reservation back. The row must end cancelled, not
// pending in a campaign that is never claimed again.
func TestReservationUndo_ClosesTheRowWhenTheCampaignWasCancelledMeanwhile(t *testing.T) {
	pool := pgtest.NewMigratedPool(t)
	c := dt.Campaign(t, pool, "sending")
	id := dt.Delivery(t, pool, c, "sms", nil)
	res := reserve(t, pool, id)
	if ok, err := delivery.CancelCampaign(ctx(), pool, c); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if r := dt.Get(t, pool, id); r.Status != "in_flight" {
		t.Fatalf("cancellation must leave the reserved row to its attempt: %+v", r)
	}
	out, err := res.Undo(ctx(), pool)
	if err != nil || !out.Done || out.Status != "cancelled" || out.FinalReason != "campaign_cancelled" {
		t.Fatalf("%+v %v", out, err)
	}
	r := dt.Get(t, pool, id)
	if r.Status != "cancelled" || r.FinalReason != "campaign_cancelled" || r.Attempts != 0 || r.LeaseToken != "" {
		t.Errorf("row: %+v", r)
	}
	if a := dt.Attempts(t, pool, id); len(a) != 0 {
		t.Errorf("attempts: %+v", a)
	}
	if n := dt.Count(t, pool, `SELECT count(*) FROM deliveries WHERE status NOT IN ('sent','failed','skipped','cancelled')`); n != 0 {
		t.Errorf("%d non-terminal rows left in the cancelled campaign", n)
	}
}

func TestReservationUndo_AfterStartIsRefusedAndChangesNothing(t *testing.T) {
	pool := pgtest.NewMigratedPool(t)
	c := dt.Campaign(t, pool, "sending")
	id := dt.Delivery(t, pool, c, "sms", nil)
	res := reserve(t, pool, id)
	if !res.Start() {
		t.Fatal("Start")
	}
	if res.Start() {
		t.Error("a second Start must fail")
	}
	before := dt.Get(t, pool, id)
	if _, err := res.Undo(ctx(), pool); !errors.Is(err, delivery.ErrAlreadyStarted) {
		t.Errorf("undo after start: %v", err)
	}
	if after := dt.Get(t, pool, id); after.Status != "in_flight" || after.Attempts != before.Attempts || len(dt.Attempts(t, pool, id)) != 1 {
		t.Errorf("a started attempt was touched: %+v", after)
	}
}

func TestReservation_ConcurrentStartAndUndoSettleExactlyOnce(t *testing.T) {
	pool := pgtest.NewMigratedPool(t)
	c := dt.Campaign(t, pool, "sending")
	const n = 40
	var starts, undos int
	for i := 0; i < n; i++ {
		id := dt.Delivery(t, pool, c, "sms", nil)
		res := reserve(t, pool, id)
		var started bool
		var out delivery.UndoOutcome
		var undoErr error
		var wg sync.WaitGroup
		gate := make(chan struct{})
		wg.Add(2)
		go func() { defer wg.Done(); <-gate; started = res.Start() }()
		go func() { defer wg.Done(); <-gate; out, undoErr = res.Undo(ctx(), pool) }()
		close(gate)
		wg.Wait()
		r := dt.Get(t, pool, id)
		switch {
		case started && errors.Is(undoErr, delivery.ErrAlreadyStarted):
			starts++
			if r.Status != "in_flight" || r.Attempts != 1 {
				t.Errorf("start won but the row changed: %+v", r)
			}
			dt.Exec(t, pool, `UPDATE deliveries SET locked_until = now() - interval '1 second' WHERE id = $1`, id) // let the next claim skip it
		case !started && undoErr == nil && out.Done:
			undos++
			if r.Status != "pending" || r.Attempts != 0 {
				t.Errorf("undo won but the row is %+v", r)
			}
			dt.Exec(t, pool, `UPDATE deliveries SET status = 'skipped', final_reason = 'consent_revoked' WHERE id = $1`, id)
		default:
			t.Fatalf("iteration %d: started=%v undo=%+v err=%v", i, started, out, undoErr)
		}
		dt.Exec(t, pool, `UPDATE deliveries SET status = 'failed', final_reason = 'rejected', locked_by = NULL, locked_until = NULL, lease_token = NULL WHERE id = $1 AND status = 'in_flight'`, id)
		dt.Exec(t, pool, `UPDATE delivery_attempts SET finished_at = now(), outcome = 'permanent' WHERE delivery_id = $1 AND finished_at IS NULL`, id)
	}
	t.Logf("%d races: Start won %d, Undo won %d", n, starts, undos)
}

func TestReservationUndo_RollsBackWhenTheAttemptRecordDoesNotMatch(t *testing.T) {
	pool := pgtest.NewMigratedPool(t)
	c := dt.Campaign(t, pool, "sending")
	for name, tamper := range map[string]string{
		"attempt record already closed": `UPDATE delivery_attempts SET finished_at = now(), outcome = 'ambiguous' WHERE delivery_id = $1`,
		"attempt record missing":        `DELETE FROM delivery_attempts WHERE delivery_id = $1`,
	} {
		t.Run(name, func(t *testing.T) {
			id := dt.Delivery(t, pool, c, "sms", nil)
			res := reserve(t, pool, id)
			dt.Exec(t, pool, tamper, id)
			before := fmt.Sprintf("%+v", dt.Get(t, pool, id))
			if _, err := res.Undo(ctx(), pool); err == nil {
				t.Fatal("undo must fail when it cannot delete exactly one open attempt record")
			}
			if after := fmt.Sprintf("%+v", dt.Get(t, pool, id)); after != before {
				t.Errorf("row changed despite the rollback:\n before %+v\n after  %+v", before, after)
			}
			if res.Start() {
				t.Error("a failed Undo still settles the reservation")
			}
			dt.Exec(t, pool, `UPDATE deliveries SET status = 'failed', final_reason = 'rejected', locked_by = NULL, locked_until = NULL, lease_token = NULL WHERE id = $1`, id)
		})
	}
}

func TestReservationUndo_DatabaseErrorLeavesTheRowForTheLeaseExpiry(t *testing.T) {
	pool := pgtest.NewMigratedPool(t)
	c := dt.Campaign(t, pool, "sending")

	t.Run("cancelled context", func(t *testing.T) {
		id := dt.Delivery(t, pool, c, "sms", nil)
		res := reserve(t, pool, id)
		cctx, cancel := context.WithCancel(ctx())
		cancel()
		if _, err := res.Undo(cctx, pool); err == nil {
			t.Fatal("expected an error")
		}
		if r := dt.Get(t, pool, id); r.Status != "in_flight" || r.Attempts != 1 || r.LeaseToken == "" {
			t.Errorf("row: %+v", r)
		}
		if res.Start() {
			t.Error("the reservation must stay settled after a failed Undo")
		}
		dt.Exec(t, pool, `UPDATE deliveries SET status = 'failed', final_reason = 'rejected', locked_by = NULL, locked_until = NULL, lease_token = NULL WHERE id = $1`, id)
	})

	t.Run("lock wait timeout inside the transaction", func(t *testing.T) {
		id := dt.Delivery(t, pool, c, "sms", nil)
		res := reserve(t, pool, id)
		blocker, err := pool.Begin(ctx())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = blocker.Rollback(ctx()) }()
		if _, err := blocker.Exec(ctx(), `SELECT 1 FROM deliveries WHERE id = $1 FOR UPDATE`, id); err != nil {
			t.Fatal(err)
		}
		tctx, cancel := context.WithTimeout(ctx(), 300*time.Millisecond)
		defer cancel()
		if _, err := res.Undo(tctx, pool); err == nil {
			t.Fatal("expected an error")
		}
		_ = blocker.Rollback(ctx())
		if r := dt.Get(t, pool, id); r.Status != "in_flight" || r.Attempts != 1 || len(dt.Attempts(t, pool, id)) != 1 {
			t.Errorf("row: %+v", r)
		}
		// What happens next is the D-17 path: the lease expires and the
		// claim counts the attempt as ambiguous.
		dt.Exec(t, pool, `UPDATE deliveries SET locked_until = now() - interval '1 second' WHERE id = $1`, id)
		if again := claimOnly(t, pool, id); !again.WasInFlight {
			t.Error("expected the over-counting reclaim")
		}
	})
}

func TestReleaseAfterFailedPreSend(t *testing.T) {
	pool := pgtest.NewMigratedPool(t)
	c := dt.Campaign(t, pool, "sending")

	t.Run("pre-send rolled back: the lease is returned at once", func(t *testing.T) {
		id := dt.Delivery(t, pool, c, "sms", nil)
		d := claimOnly(t, pool, id)
		out, err := delivery.ReleaseAfterFailedPreSend(ctx(), pool, d)
		if err != nil || !out.Done || out.Status != "pending" {
			t.Fatalf("%+v %v", out, err)
		}
		if r := dt.Get(t, pool, id); r.Status != "pending" || r.Attempts != 0 || r.LeaseToken != "" {
			t.Errorf("row: %+v", r)
		}
	})
	t.Run("pre-send committed but reported an error: the attempt is taken back", func(t *testing.T) {
		id := dt.Delivery(t, pool, c, "sms", nil)
		d := claimOnly(t, pool, id)
		if pre, err := delivery.PreSend(ctx(), pool, d, pol, always); err != nil || !pre.Proceed {
			t.Fatal(pre, err)
		}
		out, err := delivery.ReleaseAfterFailedPreSend(ctx(), pool, d)
		if err != nil || !out.Done || out.Status != "pending" {
			t.Fatalf("%+v %v", out, err)
		}
		if r := dt.Get(t, pool, id); r.Status != "pending" || r.Attempts != 0 || len(dt.Attempts(t, pool, id)) != 0 {
			t.Errorf("row: %+v", r)
		}
	})
	t.Run("a row cancelled meanwhile is left alone", func(t *testing.T) {
		c2 := dt.Campaign(t, pool, "sending")
		id := dt.Delivery(t, pool, c2, "email", nil)
		var d delivery.Delivery
		for _, x := range claim(t, pool, "email", "w1", 10) {
			if x.ID == id {
				d = x
			}
		}
		if ok, err := delivery.CancelCampaign(ctx(), pool, c2); !ok || err != nil {
			t.Fatal(ok, err)
		}
		if out, err := delivery.ReleaseAfterFailedPreSend(ctx(), pool, d); err != nil || out.Done {
			t.Errorf("%+v %v", out, err)
		}
		if r := dt.Get(t, pool, id); r.Status != "cancelled" {
			t.Errorf("row: %+v", r)
		}
	})
}
