//go:build integration

package store_test

import (
	"context"
	"strings"
	"testing"

	"smartcampaigncomposer/internal/testutil/pgtest"
)

// TestDeliveryConstraints checks the CHECK / UNIQUE constraints that guard the
// delivery state machine, attempt budget and payload shape.
func TestDeliveryConstraints(t *testing.T) {
	ctx := context.Background()
	pool := pgtest.NewMigratedPool(t)
	f := newFixture(t, pool)

	leased := map[string]any{"status": "leased", "lease_token": "00000000-0000-0000-0000-000000000001",
		"locked_by": "w1", "locked_until": "2030-01-01T00:00:00Z"}
	with := func(base map[string]any, kv map[string]any) map[string]any {
		out := map[string]any{}
		for k, v := range base {
			out[k] = v
		}
		for k, v := range kv {
			out[k] = v
		}
		return out
	}

	tests := []struct {
		name           string
		base           map[string]any
		overrides      map[string]any
		wantConstraint string // empty: insert must succeed
	}{
		// Attempt budget (MAX_ATTEMPTS_TOTAL = 8) and counter consistency.
		{"8 attempts allowed", f.smsDefaults(), map[string]any{"attempt_count": 8}, ""},
		{"9 attempts rejected", f.smsDefaults(), map[string]any{"attempt_count": 9}, "deliveries_attempt_limit"},
		{"negative attempts rejected", f.smsDefaults(), map[string]any{"attempt_count": -1}, "deliveries_attempt_limit"},
		{"errors + throttles within attempts", f.smsDefaults(),
			map[string]any{"attempt_count": 3, "error_count": 2, "throttle_count": 1}, ""},
		{"errors + throttles exceeding attempts", f.smsDefaults(),
			map[string]any{"attempt_count": 2, "error_count": 2, "throttle_count": 1}, "deliveries_counters_consistent"},

		// Final reason must match the status.
		{"failed with retry_deadline_exceeded", f.smsDefaults(),
			map[string]any{"status": "failed", "final_reason": "retry_deadline_exceeded"}, ""},
		{"failed never attempted keeps zero attempts", f.smsDefaults(),
			map[string]any{"status": "failed", "final_reason": "retry_deadline_exceeded", "attempt_count": 0}, ""},
		{"failed without reason", f.smsDefaults(),
			map[string]any{"status": "failed"}, "deliveries_final_reason_matches_status"},
		{"failed with skip reason", f.smsDefaults(),
			map[string]any{"status": "failed", "final_reason": "consent_revoked"}, "deliveries_final_reason_matches_status"},
		{"unknown upper-case reason", f.smsDefaults(),
			map[string]any{"status": "failed", "final_reason": "DEADLINE_EXCEEDED"}, "deliveries_final_reason_matches_status"},
		{"pending with a reason", f.smsDefaults(),
			map[string]any{"final_reason": "sent"}, "deliveries_final_reason_matches_status"},
		{"skipped for consent", f.smsDefaults(),
			map[string]any{"status": "skipped", "final_reason": "consent_revoked"}, ""},
		{"cancelled outcome unknown", f.smsDefaults(),
			map[string]any{"status": "cancelled", "final_reason": "cancelled_outcome_unknown"}, ""},
		{"sent without provider ack", f.smsDefaults(),
			map[string]any{"status": "sent", "final_reason": "sent"}, "deliveries_sent_has_provider_ack"},
		{"unknown status", f.smsDefaults(), map[string]any{"status": "queued"}, "deliveries_status_check"},

		// Lease fields.
		{"leased with lease fields", f.smsDefaults(), leased, ""},
		{"leased without lease token", f.smsDefaults(),
			with(leased, map[string]any{"lease_token": nil}), "deliveries_lease_fields"},
		{"in_flight without locked_until", f.smsDefaults(),
			with(leased, map[string]any{"status": "in_flight", "locked_until": nil}), "deliveries_lease_fields"},

		// SMS must fit one segment; e-mail subject ≤ 80.
		{"GSM-7 160 units", f.smsDefaults(), map[string]any{"sms_units": 160}, ""},
		{"GSM-7 161 units", f.smsDefaults(), map[string]any{"sms_units": 161}, "deliveries_sms_payload"},
		{"UCS-2 70 units", f.smsDefaults(), map[string]any{"sms_encoding": "UCS2", "sms_units": 70}, ""},
		{"UCS-2 71 units", f.smsDefaults(), map[string]any{"sms_encoding": "UCS2", "sms_units": 71}, "deliveries_sms_payload"},
		{"SMS without encoding", f.smsDefaults(), map[string]any{"sms_encoding": nil}, "deliveries_sms_payload"},
		{"SMS without units", f.smsDefaults(), map[string]any{"sms_units": nil}, "deliveries_sms_payload"},
		{"sent without reason", f.smsDefaults(),
			map[string]any{"status": "sent", "provider_message_id": "pm_1", "sent_at": "2026-12-05T00:00:00Z"},
			"deliveries_final_reason_matches_status"},
		{"SMS with subject", f.smsDefaults(), map[string]any{"subject": "x"}, "deliveries_sms_payload"},
		{"e-mail subject 80 chars (Turkish)", f.emailDefaults(),
			map[string]any{"subject": strings.Repeat("ş", 80)}, ""},
		{"e-mail subject 81 chars", f.emailDefaults(),
			map[string]any{"subject": strings.Repeat("ş", 81)}, "deliveries_email_payload"},
		{"e-mail without subject", f.emailDefaults(), map[string]any{"subject": nil}, "deliveries_email_payload"},
		{"bad payload hash", f.smsDefaults(), map[string]any{"payload_hash": "xyz"}, "deliveries_payload_hash_check"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// A fresh campaign per case keeps the UNIQUE constraint out of the way.
			base := with(tt.base, map[string]any{"campaign_id": insertApprovedCampaign(t, pool)})
			_, err := insertDelivery(ctx, pool, base, tt.overrides)
			if tt.wantConstraint == "" {
				if err != nil {
					t.Fatalf("insert rejected: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("insert accepted, want violation of %s", tt.wantConstraint)
			}
			if got := pgError(t, err).ConstraintName; got != tt.wantConstraint {
				t.Fatalf("violated %q, want %q (%v)", got, tt.wantConstraint, err)
			}
		})
	}
}

func TestDeliveryConstraints_OnePerRecipientAndChannel(t *testing.T) {
	ctx := context.Background()
	pool := pgtest.NewMigratedPool(t)
	f := newFixture(t, pool)

	if _, err := insertDelivery(ctx, pool, f.smsDefaults(), nil); err != nil {
		t.Fatal(err)
	}
	// Same recipient, other channel: allowed.
	if _, err := insertDelivery(ctx, pool, f.emailDefaults(), nil); err != nil {
		t.Fatalf("e-mail for the same user rejected: %v", err)
	}
	// Same campaign, user and channel again: rejected.
	_, err := insertDelivery(ctx, pool, f.smsDefaults(), nil)
	if err == nil {
		t.Fatal("duplicate delivery accepted")
	}
	if got := pgError(t, err).ConstraintName; got != "deliveries_one_per_recipient_channel" {
		t.Fatalf("violated %q", got)
	}
}

func TestDeliveryConstraints_UpdatePathIsChecked(t *testing.T) {
	// Constraints also hold for worker updates, not only inserts.
	ctx := context.Background()
	pool := pgtest.NewMigratedPool(t)
	f := newFixture(t, pool)
	id, err := insertDelivery(ctx, pool, f.smsDefaults(), map[string]any{"attempt_count": 8})
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(ctx, `UPDATE deliveries SET attempt_count = attempt_count + 1 WHERE id = $1`, id)
	if err == nil {
		t.Fatal("ninth attempt accepted")
	}
	if got := pgError(t, err).ConstraintName; got != "deliveries_attempt_limit" {
		t.Fatalf("violated %q", got)
	}
	_, err = pool.Exec(ctx, `UPDATE deliveries SET status = 'failed', final_reason = 'retry_deadline_exceeded' WHERE id = $1`, id)
	if err != nil {
		t.Fatalf("deadline failure rejected: %v", err)
	}
}

func TestProviderConstraints(t *testing.T) {
	ctx := context.Background()
	pool := pgtest.NewPool(t, pgtest.NewDatabase(t, "provider"))

	insert := func(key, outcome string, status int, msgID any) error {
		_, err := pool.Exec(ctx, `INSERT INTO idempotency_records
			(idempotency_key, channel, recipient, payload_hash, outcome, http_status, response_body, provider_msg_id, created_at)
			VALUES ($1, 'sms', '+905321234567', 'h', $2, $3, '{}', $4, now())`, key, outcome, status, msgID)
		return err
	}
	if err := insert("k1", "accepted", 200, "pm_1"); err != nil {
		t.Fatalf("accepted record rejected: %v", err)
	}
	if err := insert("k2", "rejected", 400, nil); err != nil {
		t.Fatalf("rejected record rejected: %v", err)
	}
	if err := insert("k1", "accepted", 200, "pm_2"); err == nil {
		t.Fatal("duplicate idempotency key accepted")
	}
	if err := insert("k3", "accepted", 200, nil); err == nil {
		t.Fatal("accepted record without provider message id accepted")
	}
	if err := insert("k4", "accepted", 503, "pm_4"); err == nil {
		t.Fatal("transient status recorded")
	}
}
