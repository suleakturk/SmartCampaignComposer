// Command seed loads the deterministic fake customer data set.
//
// By default it refuses to touch a database that already has users and exits
// successfully, so `docker compose up` can run it on every start. Pass -reset
// to truncate customer data, campaigns and deliveries and load again.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"smartcampaigncomposer/internal/seed"
	"smartcampaigncomposer/internal/store"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil)).With("service", "seed")
	if err := run(logger); err != nil {
		logger.Error("seed failed", "err", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	users := flag.Int("users", seed.DefaultUsers, "number of users to generate")
	seedValue := flag.Uint64("seed", seed.DefaultSeed, "random seed; the same seed and anchor give the same data")
	anchorFlag := flag.String("anchor", "", "data set 'now' as RFC 3339 (default: today 00:00 UTC)")
	reset := flag.Bool("reset", false, "truncate customer data, campaigns and deliveries before loading")
	flag.Parse()

	if *users < 1 {
		return fmt.Errorf("-users must be at least 1")
	}
	anchor := time.Now().UTC().Truncate(24 * time.Hour)
	if *anchorFlag != "" {
		t, err := time.Parse(time.RFC3339, *anchorFlag)
		if err != nil {
			return fmt.Errorf("-anchor: %w", err)
		}
		anchor = t.UTC()
	}
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		return fmt.Errorf("DATABASE_URL is required")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	pool, err := store.OpenPool(ctx, url)
	if err != nil {
		return err
	}
	defer pool.Close()

	cfg := seed.Config{Seed: *seedValue, Users: *users, Anchor: anchor}
	ds := seed.Generate(cfg)
	err = seed.Load(ctx, pool, ds, seed.LoadOptions{Reset: *reset})
	if errors.Is(err, seed.ErrAlreadySeeded) {
		logger.Info("database already seeded; nothing to do (use -reset to reload)")
		return nil
	}
	if err != nil {
		return err
	}

	s := seed.Summarize(ds, anchor)
	logger.Info("seed loaded",
		"seed", cfg.Seed, "anchor", anchor, "reset", *reset,
		"users", s.Users,
		"email_missing", s.EmailMissing, "email_invalid", s.EmailInvalid,
		"phone_missing", s.PhoneMissing, "phone_invalid", s.PhoneInvalid,
		"consents", s.Consents, "events", s.Events,
		"cart_abandoners_30d", s.CartAbandoners30d, "ucs2_names", s.UCS2Names,
	)
	return nil
}
