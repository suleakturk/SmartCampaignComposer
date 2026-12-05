//go:build integration

package seed_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"smartcampaigncomposer/internal/contact"
	"smartcampaigncomposer/internal/seed"
	"smartcampaigncomposer/internal/testutil/pgtest"
)

var anchor = time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)

func generate() seed.Dataset {
	return seed.Generate(seed.Config{Seed: seed.DefaultSeed, Users: seed.DefaultUsers, Anchor: anchor})
}

// TestLoad_DatabaseMatchesGeneratedStats loads the default data set and
// recomputes every statistic in SQL. Address classification runs with the
// same patterns the audience queries will use, proving they behave the same
// in Postgres as in Go.
func TestLoad_DatabaseMatchesGeneratedStats(t *testing.T) {
	ctx := context.Background()
	pool := pgtest.NewMigratedPool(t)
	ds := generate()
	want := seed.Summarize(ds, anchor)

	if err := seed.Load(ctx, pool, ds, seed.LoadOptions{}); err != nil {
		t.Fatalf("load: %v", err)
	}

	var got seed.Stats
	err := pool.QueryRow(ctx, `
		SELECT
			(SELECT count(*) FROM users),
			(SELECT count(*) FROM cities),
			(SELECT count(*) FILTER (WHERE coalesce(btrim(email), '') = '') FROM users),
			(SELECT count(*) FILTER (WHERE coalesce(btrim(email), '') <> '' AND btrim(email) !~ $1) FROM users),
			(SELECT count(*) FILTER (WHERE coalesce(btrim(phone), '') = '') FROM users),
			(SELECT count(*) FILTER (WHERE coalesce(btrim(phone), '') <> '' AND btrim(phone) !~ $2) FROM users)`,
		contact.EmailPattern, contact.PhonePattern).
		Scan(&got.Users, &got.Cities, &got.EmailMissing, &got.EmailInvalid, &got.PhoneMissing, &got.PhoneInvalid)
	if err != nil {
		t.Fatal(err)
	}
	if got.Users != want.Users || got.Cities != want.Cities {
		t.Errorf("users/cities = %d/%d, want %d/%d", got.Users, got.Cities, want.Users, want.Cities)
	}
	if got.EmailMissing != want.EmailMissing || got.EmailInvalid != want.EmailInvalid {
		t.Errorf("email missing/invalid = %d/%d, want %d/%d (Go and SQL classification disagree)",
			got.EmailMissing, got.EmailInvalid, want.EmailMissing, want.EmailInvalid)
	}
	if got.PhoneMissing != want.PhoneMissing || got.PhoneInvalid != want.PhoneInvalid {
		t.Errorf("phone missing/invalid = %d/%d, want %d/%d (Go and SQL classification disagree)",
			got.PhoneMissing, got.PhoneInvalid, want.PhoneMissing, want.PhoneInvalid)
	}

	rows, err := pool.Query(ctx, `SELECT channel, status, count(*) FROM user_consents GROUP BY 1, 2`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var ch, st string
		var n int
		if err := rows.Scan(&ch, &st, &n); err != nil {
			t.Fatal(err)
		}
		if want.Consents[ch][st] != n {
			t.Errorf("consents %s/%s = %d, want %d", ch, st, n, want.Consents[ch][st])
		}
	}
	rows.Close()

	rows, err = pool.Query(ctx, `SELECT type, count(*) FROM events GROUP BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var typ string
		var n int
		if err := rows.Scan(&typ, &n); err != nil {
			t.Fatal(err)
		}
		if want.Events[typ] != n {
			t.Errorf("events %s = %d, want %d", typ, n, want.Events[typ])
		}
	}
	rows.Close()

	// The case study's example audience exists in the database.
	var abandoners int
	if err := pool.QueryRow(ctx, `
		SELECT count(DISTINCT user_id) FROM events c
		WHERE c.type = 'cart_add' AND c.occurred_at >= $1::timestamptz - interval '30 days'
		  AND NOT EXISTS (SELECT 1 FROM events p WHERE p.user_id = c.user_id AND p.type = 'purchase'
		                  AND p.occurred_at >= $1::timestamptz - interval '30 days')`, anchor).Scan(&abandoners); err != nil {
		t.Fatal(err)
	}
	if abandoners != want.CartAbandoners30d || abandoners == 0 {
		t.Errorf("cart abandoners = %d, want %d (> 0)", abandoners, want.CartAbandoners30d)
	}

	// Sequence was advanced past the explicit ids.
	var nextID int64
	if err := pool.QueryRow(ctx, `INSERT INTO users (first_name, last_name, city_code, created_at, updated_at)
		VALUES ('Yeni', 'Kullanıcı', 'ankara', now(), now()) RETURNING id`).Scan(&nextID); err != nil {
		t.Fatalf("insert after seed: %v", err)
	}
	if nextID != int64(want.Users)+1 {
		t.Errorf("next user id = %d, want %d", nextID, want.Users+1)
	}
}

func TestLoad_RefusesToLoadTwiceWithoutReset(t *testing.T) {
	ctx := context.Background()
	pool := pgtest.NewMigratedPool(t)
	ds := seed.Generate(seed.Config{Seed: 1, Users: 50, Anchor: anchor})
	if err := seed.Load(ctx, pool, ds, seed.LoadOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := seed.Load(ctx, pool, ds, seed.LoadOptions{}); !errors.Is(err, seed.ErrAlreadySeeded) {
		t.Fatalf("second load: err = %v, want ErrAlreadySeeded", err)
	}
}

// TestLoad_IsDeterministic loads the same configuration into two separate
// databases (and reloads one with Reset) and compares table fingerprints.
func TestLoad_IsDeterministic(t *testing.T) {
	ctx := context.Background()
	cfg := seed.Config{Seed: seed.DefaultSeed, Users: 1000, Anchor: anchor}

	a := pgtest.NewMigratedPool(t)
	b := pgtest.NewMigratedPool(t)
	if err := seed.Load(ctx, a, seed.Generate(cfg), seed.LoadOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := seed.Load(ctx, b, seed.Generate(cfg), seed.LoadOptions{}); err != nil {
		t.Fatal(err)
	}
	fa, fb := fingerprint(t, a), fingerprint(t, b)
	if fa != fb {
		t.Fatalf("same config produced different databases:\n%v\n%v", fa, fb)
	}

	// Reset + reload yields the same content again.
	if err := seed.Load(ctx, a, seed.Generate(cfg), seed.LoadOptions{Reset: true}); err != nil {
		t.Fatalf("reload with reset: %v", err)
	}
	if again := fingerprint(t, a); again != fa {
		t.Fatalf("reload changed content:\n%v\n%v", fa, again)
	}

	// A different seed must change the content.
	if err := seed.Load(ctx, b, seed.Generate(seed.Config{Seed: 99, Users: 1000, Anchor: anchor}),
		seed.LoadOptions{Reset: true}); err != nil {
		t.Fatal(err)
	}
	if fingerprint(t, b) == fa {
		t.Fatal("different seed produced an identical database")
	}
}

type prints struct{ users, consents, events string }

func fingerprint(t *testing.T, pool *pgxpool.Pool) prints {
	t.Helper()
	ctx := context.Background()
	var p prints
	q := func(sql string, dst *string) {
		if err := pool.QueryRow(ctx, sql).Scan(dst); err != nil {
			t.Fatal(err)
		}
	}
	q(`SELECT md5(string_agg(row_to_json(u)::text, '|' ORDER BY id)) FROM users u`, &p.users)
	q(`SELECT md5(string_agg(row_to_json(c)::text, '|' ORDER BY user_id, channel)) FROM user_consents c`, &p.consents)
	q(`SELECT md5(string_agg(row_to_json(e)::text, '|' ORDER BY id)) FROM events e`, &p.events)
	return p
}
