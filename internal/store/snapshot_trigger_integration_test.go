//go:build integration

package store_test

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"testing"

	"smartcampaigncomposer/internal/store"
	"smartcampaigncomposer/internal/testutil/pgtest"
)

// TestSnapshotTrigger_WorkerLifecycleIsNotBlocked replays the worker's normal
// state transitions (ARCHITECTURE §7.3–7.7) and proves that the snapshot
// trigger never blocks an operational column. The steps together must touch
// every column in store.DeliveryOperationalColumns.
func TestSnapshotTrigger_WorkerLifecycleIsNotBlocked(t *testing.T) {
	ctx := context.Background()
	pool := pgtest.NewMigratedPool(t)
	f := newFixture(t, pool)
	id, err := insertDelivery(ctx, pool, f.smsDefaults(), nil)
	if err != nil {
		t.Fatalf("insert delivery: %v", err)
	}
	before := payloadJSON(t, f, id)

	steps := []struct {
		name string
		set  map[string]string // column -> SQL expression
	}{
		{"claim (pending → leased)", map[string]string{
			"status": "'leased'", "locked_by": "'worker-1'", "locked_until": "now() + interval '30 seconds'",
			"lease_token": "gen_random_uuid()", "updated_at": "now()",
		}},
		{"pre-send (leased → in_flight)", map[string]string{
			"status": "'in_flight'", "attempt_count": "attempt_count + 1", "locked_until": "now() + interval '30 seconds'",
		}},
		{"5xx (in_flight → retry_scheduled)", map[string]string{
			"status": "'retry_scheduled'", "error_count": "error_count + 1", "next_attempt_at": "now() + interval '2 seconds'",
			"last_error_code": "'http_503'", "last_error": "'service unavailable'",
			"lease_token": "NULL", "locked_by": "NULL", "locked_until": "NULL",
		}},
		{"re-claim", map[string]string{
			"status": "'leased'", "locked_by": "'worker-2'", "locked_until": "now() + interval '30 seconds'", "lease_token": "gen_random_uuid()",
		}},
		{"second attempt", map[string]string{
			"status": "'in_flight'", "attempt_count": "attempt_count + 1",
		}},
		{"429 (in_flight → retry_scheduled)", map[string]string{
			"status": "'retry_scheduled'", "throttle_count": "throttle_count + 1", "next_attempt_at": "now() + interval '5 seconds'",
			"last_error_code": "'http_429'", "lease_token": "NULL", "locked_by": "NULL", "locked_until": "NULL",
		}},
		{"third claim", map[string]string{
			"status": "'leased'", "locked_by": "'worker-1'", "locked_until": "now() + interval '30 seconds'", "lease_token": "gen_random_uuid()",
		}},
		{"third attempt", map[string]string{
			"status": "'in_flight'", "attempt_count": "attempt_count + 1",
		}},
		{"2xx (in_flight → sent)", map[string]string{
			"status": "'sent'", "final_reason": "'sent'", "provider_message_id": "'pm_123'", "sent_at": "now()",
			"lease_token": "NULL", "locked_by": "NULL", "locked_until": "NULL", "updated_at": "now()",
		}},
	}

	touched := map[string]bool{}
	for _, step := range steps {
		cols := make([]string, 0, len(step.set))
		for c := range step.set {
			cols = append(cols, c)
		}
		sort.Strings(cols)
		assignments := make([]string, len(cols))
		for i, c := range cols {
			assignments[i] = c + " = " + step.set[c]
			touched[c] = true
		}
		sql := fmt.Sprintf("UPDATE deliveries SET %s WHERE id = $1", strings.Join(assignments, ", "))
		tag, err := pool.Exec(ctx, sql, id)
		if err != nil {
			t.Fatalf("step %q was rejected: %v", step.name, err)
		}
		if tag.RowsAffected() != 1 {
			t.Fatalf("step %q updated %d rows", step.name, tag.RowsAffected())
		}
	}

	for _, c := range store.DeliveryOperationalColumns {
		if !touched[c] {
			t.Errorf("lifecycle never updated operational column %q; extend the steps", c)
		}
	}

	var status, reason string
	var attempts, errs, throttles int
	if err := pool.QueryRow(ctx,
		`SELECT status, final_reason, attempt_count, error_count, throttle_count FROM deliveries WHERE id = $1`, id).
		Scan(&status, &reason, &attempts, &errs, &throttles); err != nil {
		t.Fatal(err)
	}
	if status != "sent" || reason != "sent" || attempts != 3 || errs != 1 || throttles != 1 {
		t.Fatalf("final state = %s/%s attempts=%d errors=%d throttles=%d", status, reason, attempts, errs, throttles)
	}
	if after := payloadJSON(t, f, id); after != before {
		t.Fatalf("payload changed during lifecycle\nbefore: %s\nafter:  %s", before, after)
	}
}

// TestSnapshotTrigger_RejectsEveryPayloadColumn tries to change each payload
// column and expects the trigger's exception, with the row left untouched.
func TestSnapshotTrigger_RejectsEveryPayloadColumn(t *testing.T) {
	ctx := context.Background()
	pool := pgtest.NewMigratedPool(t)
	f := newFixture(t, pool)
	id, err := insertDelivery(ctx, pool, f.smsDefaults(), nil)
	if err != nil {
		t.Fatalf("insert delivery: %v", err)
	}

	// A different value for every payload column. A column missing here
	// fails the test, so new payload columns cannot go untested.
	changes := map[string]string{
		"id":              "gen_random_uuid()",
		"campaign_id":     "gen_random_uuid()",
		"user_id":         "user_id + 1",
		"channel":         "'email'",
		"recipient":       "'+905000000000'",
		"subject":         "'changed'",
		"body":            "body || ' (edited)'",
		"sms_encoding":    "'UCS2'",
		"sms_units":       "sms_units + 1",
		"personalization": `'{"first_name":"Mallory"}'::jsonb`,
		"payload_hash":    "repeat('f', 64)",
		"deadline_at":     "deadline_at + interval '1 hour'",
		"created_at":      "created_at - interval '1 day'",
	}

	before := rowJSON(t, pool, "deliveries", id)
	for _, col := range store.DeliveryPayloadColumns {
		t.Run(col, func(t *testing.T) {
			expr, ok := changes[col]
			if !ok {
				t.Fatalf("no change expression for payload column %q", col)
			}
			_, err := pool.Exec(ctx, fmt.Sprintf("UPDATE deliveries SET %s = %s WHERE id = $1", col, expr), id)
			if err == nil {
				t.Fatalf("update of payload column %q was accepted", col)
			}
			pgErr := pgError(t, err)
			if pgErr.Code != "P0001" {
				t.Errorf("SQLSTATE = %s, want P0001 (raised by trigger)", pgErr.Code)
			}
			want := fmt.Sprintf("deliveries snapshot column %s is immutable", col)
			if pgErr.Message != want {
				t.Errorf("message = %q, want %q", pgErr.Message, want)
			}
		})
	}
	if after := rowJSON(t, pool, "deliveries", id); after != before {
		t.Fatalf("row changed despite rejected updates\nbefore: %s\nafter:  %s", before, after)
	}
}

// TestSnapshotTrigger_AllowsUnchangedPayload: assigning a payload column its
// own value is not a change and must pass (ORMs and generic updates do this).
func TestSnapshotTrigger_AllowsUnchangedPayload(t *testing.T) {
	ctx := context.Background()
	pool := pgtest.NewMigratedPool(t)
	f := newFixture(t, pool)
	id, err := insertDelivery(ctx, pool, f.smsDefaults(), nil)
	if err != nil {
		t.Fatal(err)
	}
	assignments := make([]string, len(store.DeliveryPayloadColumns))
	for i, c := range store.DeliveryPayloadColumns {
		assignments[i] = c + " = " + c
	}
	if _, err := pool.Exec(ctx, "UPDATE deliveries SET "+strings.Join(assignments, ", ")+" WHERE id = $1", id); err != nil {
		t.Fatalf("no-op update rejected: %v", err)
	}
}

// TestDeliveryColumns_AreClassified keeps schema.go and the table in sync:
// every column is either payload or operational, never both, never neither.
func TestDeliveryColumns_AreClassified(t *testing.T) {
	pool := pgtest.NewMigratedPool(t)
	rows, err := pool.Query(context.Background(),
		`SELECT column_name FROM information_schema.columns
		 WHERE table_schema = 'public' AND table_name = 'deliveries' ORDER BY column_name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var actual []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			t.Fatal(err)
		}
		actual = append(actual, c)
	}

	for _, c := range store.DeliveryPayloadColumns {
		if slices.Contains(store.DeliveryOperationalColumns, c) {
			t.Errorf("column %q is listed as both payload and operational", c)
		}
	}
	declared := append(slices.Clone(store.DeliveryPayloadColumns), store.DeliveryOperationalColumns...)
	slices.Sort(declared)
	if !slices.Equal(actual, declared) {
		t.Fatalf("deliveries columns and store lists differ\n table: %v\n lists: %v", actual, declared)
	}
}

func TestDeliveries_DeleteIsRefused(t *testing.T) {
	ctx := context.Background()
	pool := pgtest.NewMigratedPool(t)
	f := newFixture(t, pool)
	id, err := insertDelivery(ctx, pool, f.smsDefaults(), nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(ctx, `DELETE FROM deliveries WHERE id = $1`, id)
	if err == nil {
		t.Fatal("delete was accepted")
	}
	if msg := pgError(t, err).Message; msg != "deliveries rows cannot be deleted" {
		t.Fatalf("unexpected error: %s", msg)
	}
}

func payloadJSON(t *testing.T, f fixture, id string) string {
	t.Helper()
	var s string
	sql := fmt.Sprintf(`SELECT json_build_array(%s)::text FROM deliveries WHERE id = $1`,
		strings.Join(store.DeliveryPayloadColumns, ", "))
	if err := f.pool.QueryRow(context.Background(), sql, id).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}
