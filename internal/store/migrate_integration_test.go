//go:build integration

package store_test

import (
	"context"
	"io"
	"log/slog"
	"slices"
	"testing"
	"time"

	"smartcampaigncomposer/internal/store"
	"smartcampaigncomposer/internal/testutil/pgtest"
)

var quietLogger = slog.New(slog.NewTextHandler(io.Discard, nil))

func publicTables(t *testing.T, dbURL string) []string {
	t.Helper()
	pool := pgtest.NewPool(t, dbURL)
	rows, err := pool.Query(context.Background(),
		`SELECT table_name FROM information_schema.tables
		 WHERE table_schema = 'public' AND table_type = 'BASE TABLE' ORDER BY table_name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		out = append(out, name)
	}
	return out
}

func TestMigrations_UpDownUp(t *testing.T) {
	tests := []struct {
		target      store.Database
		wantVersion int64
		wantTables  []string
	}{
		{
			target:      store.DatabaseSCC,
			wantVersion: 3,
			wantTables: []string{"campaigns", "cities", "deliveries", "delivery_attempts",
				"events", "goose_db_version", "llm_calls", "user_consents", "users"},
		},
		{
			target:      store.DatabaseProvider,
			wantVersion: 1,
			wantTables:  []string{"goose_db_version", "idempotency_records"},
		},
	}
	for _, tt := range tests {
		t.Run(string(tt.target), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			dbURL := pgtest.NewDatabase(t, "")

			m, err := store.NewMigrator(dbURL, tt.target)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = m.Close() }()

			v, err := m.Up(ctx, quietLogger)
			if err != nil {
				t.Fatalf("up: %v", err)
			}
			if v != tt.wantVersion {
				t.Fatalf("version after up = %d, want %d", v, tt.wantVersion)
			}
			if got := publicTables(t, dbURL); !slices.Equal(got, tt.wantTables) {
				t.Fatalf("tables after up = %v, want %v", got, tt.wantTables)
			}

			// Up again is a no-op.
			if v, err := m.Up(ctx, quietLogger); err != nil || v != tt.wantVersion {
				t.Fatalf("second up: version %d, err %v", v, err)
			}

			// Every migration has a working Down section.
			if err := m.DownAll(ctx); err != nil {
				t.Fatalf("down: %v", err)
			}
			if got := publicTables(t, dbURL); !slices.Equal(got, []string{"goose_db_version"}) {
				t.Fatalf("tables after down = %v, want only goose_db_version", got)
			}

			// And the schema can be rebuilt from scratch.
			if v, err := m.Up(ctx, quietLogger); err != nil || v != tt.wantVersion {
				t.Fatalf("up after down: version %d, err %v", v, err)
			}
		})
	}
}

func TestMigrations_DownRemovesTriggerFunctions(t *testing.T) {
	ctx := context.Background()
	dbURL := pgtest.NewDatabase(t, "")
	m, err := store.NewMigrator(dbURL, store.DatabaseSCC)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Close() }()
	if _, err := m.Up(ctx, quietLogger); err != nil {
		t.Fatal(err)
	}
	if err := m.DownAll(ctx); err != nil {
		t.Fatal(err)
	}
	pool := pgtest.NewPool(t, dbURL)
	var n int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
		 WHERE n.nspname = 'public'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("%d functions left in public schema after down", n)
	}
}

func TestMigrate_ConcurrentRunnersAreSerialised(t *testing.T) {
	dbURL := pgtest.NewDatabase(t, "")
	errs := make(chan error, 3)
	for range 3 {
		go func() {
			_, err := store.Migrate(context.Background(), quietLogger, dbURL, store.DatabaseSCC)
			errs <- err
		}()
	}
	for range 3 {
		if err := <-errs; err != nil {
			t.Fatalf("concurrent migrate failed: %v", err)
		}
	}
	if got := publicTables(t, dbURL); len(got) != 9 {
		t.Fatalf("unexpected tables after concurrent migrate: %v", got)
	}
}
