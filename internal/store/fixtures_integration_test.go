//go:build integration

package store_test

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// fixture holds the parent rows a delivery needs.
type fixture struct {
	pool       *pgxpool.Pool
	userID     int64
	campaignID string
}

// newFixture creates a city, a user and an approved (sending) campaign.
func newFixture(t *testing.T, pool *pgxpool.Pool) fixture {
	t.Helper()
	ctx := context.Background()
	mustExec(t, pool, `INSERT INTO cities (code, name) VALUES ('istanbul', 'İstanbul') ON CONFLICT DO NOTHING`)

	var userID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (first_name, last_name, email, phone, city_code, created_at, updated_at)
		VALUES ('Ayşe', 'Yılmaz', 'ayse@example.com', '+905321234567', 'istanbul', now(), now())
		RETURNING id`).Scan(&userID); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	return fixture{pool: pool, userID: userID, campaignID: insertApprovedCampaign(t, pool)}
}

func insertApprovedCampaign(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(context.Background(), `
		INSERT INTO campaigns (id, name, brief, status, channels, segment, segment_version,
			sms_body, email_subject, email_body, content_version,
			approved_at, approved_segment_version, approved_content_version, approved_content_hash,
			audience_breakdown, created_at, updated_at)
		VALUES (gen_random_uuid(), 'Sepet hatırlatma', 'brief', 'sending', '{sms,email}', '{"op":"and"}', 1,
			'Merhaba {{first_name}}', 'Sepetin seni bekliyor', 'Gövde', 1,
			now(), 1, 1, repeat('a', 64), '{}', now(), now())
		RETURNING id`).Scan(&id); err != nil {
		t.Fatalf("insert campaign: %v", err)
	}
	return id
}

// smsDefaults is a valid pending SMS delivery.
func (f fixture) smsDefaults() map[string]any {
	return map[string]any{
		"campaign_id":     f.campaignID,
		"user_id":         f.userID,
		"channel":         "sms",
		"recipient":       "+905321234567",
		"body":            "Merhaba Ayse, sepetin seni bekliyor",
		"sms_encoding":    "GSM7",
		"sms_units":       35,
		"personalization": `{"first_name":"Ayse"}`,
		"payload_hash":    strings.Repeat("ab", 32),
		"status":          "pending",
	}
}

// emailDefaults is a valid pending e-mail delivery.
func (f fixture) emailDefaults() map[string]any {
	return map[string]any{
		"campaign_id":     f.campaignID,
		"user_id":         f.userID,
		"channel":         "email",
		"recipient":       "ayse@example.com",
		"subject":         "Sepetin seni bekliyor",
		"body":            "Merhaba Ayşe",
		"personalization": `{"first_name":"Ayşe"}`,
		"payload_hash":    strings.Repeat("cd", 32),
		"status":          "pending",
	}
}

// insertDelivery inserts a delivery built from base with overrides applied.
// Timestamps default to now(). Column names come from test code only.
func insertDelivery(ctx context.Context, pool *pgxpool.Pool, base map[string]any, overrides map[string]any) (string, error) {
	vals := map[string]any{}
	for k, v := range base {
		vals[k] = v
	}
	for k, v := range overrides {
		vals[k] = v
	}
	cols := make([]string, 0, len(vals))
	for k := range vals {
		cols = append(cols, k)
	}
	sort.Strings(cols)

	placeholders := make([]string, len(cols))
	args := make([]any, len(cols))
	for i, c := range cols {
		placeholders[i] = fmt.Sprintf("$%d", i+1)
		args[i] = vals[c]
	}
	sql := fmt.Sprintf(`INSERT INTO deliveries (id, %s, deadline_at, created_at, next_attempt_at, updated_at)
		VALUES (gen_random_uuid(), %s, now() + interval '30 minutes', now(), now(), now())
		RETURNING id`, strings.Join(cols, ", "), strings.Join(placeholders, ", "))

	var id string
	err := pool.QueryRow(ctx, sql, args...).Scan(&id)
	return id, err
}

func mustExec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("exec %q: %v", sql, err)
	}
}

// pgError extracts the Postgres error, failing the test if err is not one.
func pgError(t *testing.T, err error) *pgconn.PgError {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		t.Fatalf("expected a Postgres error, got %v", err)
	}
	return pgErr
}

// rowJSON returns the full row as JSON text, for before/after comparisons.
func rowJSON(t *testing.T, pool *pgxpool.Pool, table, id string) string {
	t.Helper()
	var s string
	q := fmt.Sprintf(`SELECT row_to_json(x)::text FROM %s x WHERE id = $1`, table)
	if err := pool.QueryRow(context.Background(), q, id).Scan(&s); err != nil {
		t.Fatalf("read %s row: %v", table, err)
	}
	return s
}
