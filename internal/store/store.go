// Package store owns database access: connection pools, migrations and the
// schema facts other packages rely on.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib" // registers the "pgx" database/sql driver for goose
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"

	"smartcampaigncomposer/migrations"
)

// Database identifies which migration set applies to a connection.
type Database string

const (
	// DatabaseSCC is the application database.
	DatabaseSCC Database = "scc"
	// DatabaseProvider is the mock provider's own database.
	DatabaseProvider Database = "provider"
)

func (d Database) migrations() (fs.FS, error) {
	switch d {
	case DatabaseSCC:
		return migrations.SCC(), nil
	case DatabaseProvider:
		return migrations.Provider(), nil
	default:
		return nil, fmt.Errorf("unknown database %q", d)
	}
}

// OpenPool connects to Postgres and verifies the connection.
func OpenPool(ctx context.Context, url string) (*pgxpool.Pool, error) {
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, fmt.Errorf("create pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}
	return pool, nil
}

// Migrator applies the embedded migrations of one database.
type Migrator struct {
	db       *sql.DB
	provider *goose.Provider
}

// NewMigrator opens a dedicated connection for migrations. Concurrent
// migrators against the same database are serialised by a Postgres session
// advisory lock.
func NewMigrator(url string, target Database) (*Migrator, error) {
	fsys, err := target.migrations()
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("pgx", url)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("create migration lock: %w", err)
	}
	p, err := goose.NewProvider(goose.DialectPostgres, db, fsys, goose.WithSessionLocker(locker))
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("create migration provider: %w", err)
	}
	return &Migrator{db: db, provider: p}, nil
}

// Up applies all pending migrations and returns the resulting version.
func (m *Migrator) Up(ctx context.Context, logger *slog.Logger) (int64, error) {
	results, err := m.provider.Up(ctx)
	for _, r := range results {
		logger.Info("migration applied", "source", r.Source.Path, "duration", r.Duration)
	}
	if err != nil {
		return 0, fmt.Errorf("apply migrations: %w", err)
	}
	return m.provider.GetDBVersion(ctx)
}

// DownAll rolls back every migration. Used by tests to prove that each
// migration has a working Down section.
func (m *Migrator) DownAll(ctx context.Context) error {
	if _, err := m.provider.DownTo(ctx, 0); err != nil {
		return fmt.Errorf("roll back migrations: %w", err)
	}
	return nil
}

// Version returns the current schema version.
func (m *Migrator) Version(ctx context.Context) (int64, error) {
	return m.provider.GetDBVersion(ctx)
}

// Close releases the migration connection.
func (m *Migrator) Close() error {
	return errors.Join(m.provider.Close(), m.db.Close())
}

// Migrate is a convenience wrapper: apply all migrations of target at url.
func Migrate(ctx context.Context, logger *slog.Logger, url string, target Database) (int64, error) {
	m, err := NewMigrator(url, target)
	if err != nil {
		return 0, err
	}
	defer func() { _ = m.Close() }()
	return m.Up(ctx, logger)
}
