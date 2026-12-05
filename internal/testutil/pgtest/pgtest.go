//go:build integration

// Package pgtest gives integration tests an isolated, freshly migrated
// Postgres database. Each call creates a new database on the server named by
// TEST_DATABASE_URL and drops it when the test ends, so tests and packages
// can run in parallel without sharing state.
package pgtest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"log/slog"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"smartcampaigncomposer/internal/store"
)

// EnvVar names the admin connection used to create test databases.
const EnvVar = "TEST_DATABASE_URL"

// AdminURL returns TEST_DATABASE_URL. Integration tests fail (they do not
// skip) when it is missing: running with -tags integration asks for them.
func AdminURL(t testing.TB) string {
	t.Helper()
	u := os.Getenv(EnvVar)
	if u == "" {
		t.Fatalf("%s is not set; run integration tests with `make test-integration`", EnvVar)
	}
	return u
}

// NewDatabase creates an empty database and returns its URL. When target is
// non-empty the database is migrated to the latest version of that schema.
func NewDatabase(t testing.TB, target store.Database) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	admin := AdminURL(t)
	name := "scc_test_" + randomSuffix(t)

	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Fatalf("connect to %s: %v", EnvVar, err)
	}
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		_ = conn.Close(ctx)
		t.Fatalf("create test database: %v", err)
	}
	_ = conn.Close(ctx)

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		conn, err := pgx.Connect(ctx, admin)
		if err != nil {
			t.Errorf("connect for cleanup: %v", err)
			return
		}
		defer func() { _ = conn.Close(ctx) }()
		if _, err := conn.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)"); err != nil {
			t.Errorf("drop test database: %v", err)
		}
	})

	dbURL := withDatabase(t, admin, name)
	if target != "" {
		if _, err := store.Migrate(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)), dbURL, target); err != nil {
			t.Fatalf("migrate test database: %v", err)
		}
	}
	return dbURL
}

// NewPool opens a pool to dbURL that is closed when the test ends.
func NewPool(t testing.TB, dbURL string) *pgxpool.Pool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := store.OpenPool(ctx, dbURL)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// NewMigratedPool is the common case: a fresh, migrated application database.
func NewMigratedPool(t testing.TB) *pgxpool.Pool {
	t.Helper()
	return NewPool(t, NewDatabase(t, store.DatabaseSCC))
}

func withDatabase(t testing.TB, raw, name string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse %s: %v", EnvVar, err)
	}
	u.Path = "/" + name
	return u.String()
}

func randomSuffix(t testing.TB) string {
	t.Helper()
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}
