// Command migrate applies the embedded schema migrations.
//
// It migrates the application database (DATABASE_URL) and, when
// PROVIDER_DATABASE_URL is set, the mock provider database. Concurrent runs
// are serialised by a Postgres advisory lock, so it is safe to start twice.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"smartcampaigncomposer/internal/store"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil)).With("service", "migrate")
	if err := run(logger); err != nil {
		logger.Error("migrate failed", "err", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	target := flag.String("target", "all", "which database to migrate: scc, provider or all")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	jobs := []struct {
		db     store.Database
		envVar string
	}{
		{store.DatabaseSCC, "DATABASE_URL"},
		{store.DatabaseProvider, "PROVIDER_DATABASE_URL"},
	}
	ran := 0
	for _, j := range jobs {
		if *target != "all" && *target != string(j.db) {
			continue
		}
		url := os.Getenv(j.envVar)
		if url == "" {
			if *target == string(j.db) {
				return fmt.Errorf("%s is required to migrate %s", j.envVar, j.db)
			}
			logger.Info("skipping database: url not set", "database", j.db, "env", j.envVar)
			continue
		}
		version, err := store.Migrate(ctx, logger.With("database", j.db), url, j.db)
		if err != nil {
			return fmt.Errorf("%s: %w", j.db, err)
		}
		logger.Info("database up to date", "database", j.db, "version", version)
		ran++
	}
	if ran == 0 {
		return fmt.Errorf("nothing migrated for target %q", *target)
	}
	return nil
}
