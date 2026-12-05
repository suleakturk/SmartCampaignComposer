//go:build integration

// Package deliverytest builds campaigns and deliveries directly in the
// database for the delivery and dispatch integration tests. Phase 6 adds the
// real approval transaction; until then these fixtures stand in for it.
package deliverytest

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func exec(t testing.TB, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("exec %q: %v", sql, err)
	}
}

// Campaign inserts an approved campaign in the given status (sending,
// completed or cancelled) and returns its id.
func Campaign(t testing.TB, pool *pgxpool.Pool, status string) string {
	t.Helper()
	exec(t, pool, `INSERT INTO cities (code, name) VALUES ('istanbul', 'İstanbul') ON CONFLICT DO NOTHING`)
	var id string
	if err := pool.QueryRow(context.Background(), `
		INSERT INTO campaigns (id, name, brief, status, channels, segment, segment_version,
			sms_body, email_subject, email_body, content_version,
			approved_at, approved_segment_version, approved_content_version, approved_content_hash,
			audience_breakdown, created_at, updated_at)
		VALUES (gen_random_uuid(), 'Test', 'brief', $1, '{sms,email}', '{"op":"and"}', 1,
			'Merhaba', 'Konu', 'Gövde', 1, now(), 1, 1, repeat('a', 64), '{}', now(), now())
		RETURNING id::text`, status).Scan(&id); err != nil {
		t.Fatalf("insert campaign: %v", err)
	}
	return id
}

// User inserts a user with the given consents ("granted", "revoked" or ""
// for no row) and returns its id.
func User(t testing.TB, pool *pgxpool.Pool, smsConsent, emailConsent string) int64 {
	t.Helper()
	ctx := context.Background()
	exec(t, pool, `INSERT INTO cities (code, name) VALUES ('istanbul', 'İstanbul') ON CONFLICT DO NOTHING`)
	var id int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (first_name, last_name, email, phone, city_code, created_at, updated_at)
		VALUES ('Ayşe', 'Yılmaz', 'ayse@example.com', '+905321234567', 'istanbul', now(), now())
		RETURNING id`).Scan(&id); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	for ch, st := range map[string]string{"sms": smsConsent, "email": emailConsent} {
		if st != "" {
			exec(t, pool, `INSERT INTO user_consents (user_id, channel, status, updated_at) VALUES ($1, $2, $3, now())`, id, ch, st)
		}
	}
	return id
}

// Delivery inserts one delivery for a new user with granted consent. Columns
// in set override the defaults (status pending, due now, deadline in 30
// minutes). Column names come from test code only.
func Delivery(t testing.TB, pool *pgxpool.Pool, campaignID, channel string, set map[string]any) string {
	t.Helper()
	userID := User(t, pool, "granted", "granted")
	vals := map[string]any{
		"campaign_id": campaignID, "user_id": userID, "channel": channel,
		"personalization": `{}`, "payload_hash": strings.Repeat("ab", 32), "status": "pending",
	}
	if channel == "sms" {
		vals["recipient"], vals["body"], vals["sms_encoding"], vals["sms_units"] = "+905321234567", "Merhaba Ayse", "GSM7", 12
	} else {
		vals["recipient"], vals["subject"], vals["body"] = "ayse@example.com", "Konu", "Merhaba Ayşe"
	}
	for k, v := range set {
		vals[k] = v
	}
	defaults := map[string]string{
		"deadline_at": "now() + interval '30 minutes'", "created_at": "now()",
		"next_attempt_at": "now()", "updated_at": "now()",
	}
	var cols, exprs []string
	var args []any
	keys := make([]string, 0, len(vals))
	for k := range vals {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		args = append(args, vals[k])
		cols = append(cols, k)
		exprs = append(exprs, fmt.Sprintf("$%d", len(args)))
	}
	for k, e := range defaults {
		if _, ok := vals[k]; !ok {
			cols = append(cols, k)
			exprs = append(exprs, e)
		}
	}
	var id string
	q := fmt.Sprintf(`INSERT INTO deliveries (id, %s) VALUES (gen_random_uuid(), %s) RETURNING id::text`,
		strings.Join(cols, ", "), strings.Join(exprs, ", "))
	if err := pool.QueryRow(context.Background(), q, args...).Scan(&id); err != nil {
		t.Fatalf("insert delivery: %v", err)
	}
	return id
}

// Bulk inserts n due deliveries of channel for n new users with granted
// consent, in one statement. Recipients are distinct and valid for the mock
// provider.
func Bulk(t testing.TB, pool *pgxpool.Pool, campaignID, channel string, n int) {
	t.Helper()
	exec(t, pool, `INSERT INTO cities (code, name) VALUES ('istanbul', 'İstanbul') ON CONFLICT DO NOTHING`)
	exec(t, pool, `
		WITH u AS (
		  INSERT INTO users (first_name, last_name, email, phone, city_code, created_at, updated_at)
		  SELECT 'U' || g, 'T', 'u' || g || '@example.com', '+90555' || lpad(g::text, 7, '0'), 'istanbul', now(), now()
		  FROM generate_series(1, $2::int) g
		  RETURNING id, email, phone
		), c AS (
		  INSERT INTO user_consents (user_id, channel, status, updated_at)
		  SELECT id, $3, 'granted', now() FROM u RETURNING user_id
		)
		INSERT INTO deliveries (id, campaign_id, user_id, channel, recipient, subject, body, sms_encoding, sms_units,
		  personalization, payload_hash, deadline_at, created_at, status, next_attempt_at, updated_at)
		SELECT gen_random_uuid(), $1, u.id, $3,
		  CASE WHEN $3 = 'sms' THEN u.phone ELSE u.email END,
		  CASE WHEN $3 = 'sms' THEN NULL ELSE 'Konu' END,
		  'Merhaba ' || u.id,
		  CASE WHEN $3 = 'sms' THEN 'GSM7' END,
		  CASE WHEN $3 = 'sms' THEN 16 END,
		  '{}', repeat('ab', 32), now() + interval '30 minutes', now(), 'pending', now(), now()
		FROM u`, campaignID, n, channel)
}

// Row is the mutable part of a delivery.
type Row struct {
	Status, FinalReason              string
	Attempts, Errors, Throttles      int
	LeaseToken, LockedBy, ProviderID string
	LastErrorCode                    string
	NextAttemptAt                    time.Time
	LockedUntil, SentAt              *time.Time
}

// Get reads a delivery's mutable columns.
func Get(t testing.TB, pool *pgxpool.Pool, id string) Row {
	t.Helper()
	var r Row
	var reason, token, by, pid, code *string
	if err := pool.QueryRow(context.Background(), `
		SELECT status, final_reason, attempt_count, error_count, throttle_count, lease_token::text, locked_by,
		       provider_message_id, last_error_code, next_attempt_at, locked_until, sent_at
		FROM deliveries WHERE id = $1`, id).Scan(&r.Status, &reason, &r.Attempts, &r.Errors, &r.Throttles,
		&token, &by, &pid, &code, &r.NextAttemptAt, &r.LockedUntil, &r.SentAt); err != nil {
		t.Fatalf("read delivery %s: %v", id, err)
	}
	deref := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	r.FinalReason, r.LeaseToken, r.LockedBy, r.ProviderID, r.LastErrorCode = deref(reason), deref(token), deref(by), deref(pid), deref(code)
	return r
}

// Attempt is one delivery_attempts row.
type Attempt struct {
	No         int
	Outcome    string
	HTTPStatus *int
	Finished   bool
}

// Attempts lists a delivery's attempt records in order.
func Attempts(t testing.TB, pool *pgxpool.Pool, id string) []Attempt {
	t.Helper()
	rows, err := pool.Query(context.Background(), `
		SELECT attempt_no, coalesce(outcome, ''), http_status, finished_at IS NOT NULL
		FROM delivery_attempts WHERE delivery_id = $1 ORDER BY attempt_no`, id)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []Attempt
	for rows.Next() {
		var a Attempt
		if err := rows.Scan(&a.No, &a.Outcome, &a.HTTPStatus, &a.Finished); err != nil {
			t.Fatal(err)
		}
		out = append(out, a)
	}
	return out
}

// Count runs a count query.
func Count(t testing.TB, pool *pgxpool.Pool, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatalf("count %q: %v", sql, err)
	}
	return n
}

// Exec runs a statement or fails the test.
func Exec(t testing.TB, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	exec(t, pool, sql, args...)
}
