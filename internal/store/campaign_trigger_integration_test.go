//go:build integration

package store_test

import (
	"context"
	"fmt"
	"testing"

	"smartcampaigncomposer/internal/testutil/pgtest"
)

func TestCampaignTrigger_DraftIsEditableApprovedIsFrozen(t *testing.T) {
	ctx := context.Background()
	pool := pgtest.NewMigratedPool(t)

	var id string
	if err := pool.QueryRow(ctx, `
		INSERT INTO campaigns (id, name, brief, status, channels, created_at, updated_at)
		VALUES (gen_random_uuid(), 'Taslak', 'brief', 'draft', '{sms}', now(), now())
		RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}

	// Before approval the definition is editable.
	mustExec(t, pool, `UPDATE campaigns SET segment = '{"op":"and"}', segment_version = 1, status = 'segment_ready' WHERE id = $1`, id)
	mustExec(t, pool, `UPDATE campaigns SET sms_body = 'Merhaba', content_version = 1, status = 'content_ready' WHERE id = $1`, id)
	mustExec(t, pool, `UPDATE campaigns SET sms_body = 'Merhaba {{first_name}}', content_version = 2 WHERE id = $1`, id)

	// Approval itself is an update of a not-yet-approved row: allowed.
	mustExec(t, pool, `UPDATE campaigns SET status = 'sending', approved_at = now(),
		approved_segment_version = 1, approved_content_version = 2, approved_content_hash = repeat('a', 64),
		audience_breakdown = '{"sms":{"eligible":1}}' WHERE id = $1`, id)

	frozen := map[string]string{
		"brief":                    "'new brief'",
		"channels":                 "'{sms,email}'",
		"segment":                  `'{"op":"or"}'`,
		"segment_explanation":      "'changed'",
		"segment_version":          "segment_version + 1",
		"sms_body":                 "'Yeni metin'",
		"email_subject":            "'Yeni konu'",
		"email_body":               "'Yeni gövde'",
		"content_version":          "content_version + 1",
		"approved_at":              "now() + interval '1 hour'",
		"approved_segment_version": "approved_segment_version + 1",
		"approved_content_version": "approved_content_version + 1",
		"approved_content_hash":    "repeat('b', 64)",
		"audience_breakdown":       `'{"sms":{"eligible":2}}'`,
	}
	for col, expr := range frozen {
		t.Run("frozen/"+col, func(t *testing.T) {
			_, err := pool.Exec(ctx, fmt.Sprintf("UPDATE campaigns SET %s = %s WHERE id = $1", col, expr), id)
			if err == nil {
				t.Fatalf("update of %s after approval accepted", col)
			}
			want := fmt.Sprintf("campaigns column %s is immutable after approval", col)
			if msg := pgError(t, err).Message; msg != want {
				t.Fatalf("message = %q, want %q", msg, want)
			}
		})
	}

	// Operational columns stay updatable after approval.
	mustExec(t, pool, `UPDATE campaigns SET name = 'Yeni ad', status = 'cancelled', cancelled_at = now(),
		updated_at = now() WHERE id = $1`, id)
	mustExec(t, pool, `UPDATE campaigns SET status = 'completed', completed_at = now() WHERE id = $1`, id)
}

func TestCampaignConstraints(t *testing.T) {
	ctx := context.Background()
	pool := pgtest.NewMigratedPool(t)

	tests := []struct {
		name, sql, wantConstraint string
	}{
		{"sending without approval",
			`INSERT INTO campaigns (id, name, brief, status, channels, created_at, updated_at)
			 VALUES (gen_random_uuid(), 'x', 'b', 'sending', '{sms}', now(), now())`,
			"campaigns_status_requires_approval"},
		{"partial approval data",
			`INSERT INTO campaigns (id, name, brief, status, channels, approved_at, created_at, updated_at)
			 VALUES (gen_random_uuid(), 'x', 'b', 'sending', '{sms}', now(), now(), now())`,
			"campaigns_approval_complete"},
		{"unknown channel",
			`INSERT INTO campaigns (id, name, brief, status, channels, created_at, updated_at)
			 VALUES (gen_random_uuid(), 'x', 'b', 'draft', '{push}', now(), now())`,
			"campaigns_channels_check"},
		{"no channel",
			`INSERT INTO campaigns (id, name, brief, status, channels, created_at, updated_at)
			 VALUES (gen_random_uuid(), 'x', 'b', 'draft', '{}', now(), now())`,
			"campaigns_channels_check"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := pool.Exec(ctx, tt.sql)
			if err == nil {
				t.Fatal("insert accepted")
			}
			if got := pgError(t, err).ConstraintName; got != tt.wantConstraint {
				t.Fatalf("violated %q, want %q (%v)", got, tt.wantConstraint, err)
			}
		})
	}
}
