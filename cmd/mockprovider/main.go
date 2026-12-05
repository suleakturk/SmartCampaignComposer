// Command mockprovider imitates an SMS/email provider: idempotent send
// endpoints, a per-channel rate limit, chaos and (optionally) admin endpoints.
// See internal/mockprovider.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"smartcampaigncomposer/internal/config"
	"smartcampaigncomposer/internal/httpserver"
	"smartcampaigncomposer/internal/mockprovider"
	"smartcampaigncomposer/internal/store"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil)).With("service", "mock-provider")
	if err := run(logger); err != nil {
		logger.Error("mock provider exited with error", "err", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg, err := config.LoadMockProvider(config.FromEnv)
	if err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := store.OpenPool(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("connect to provider database: %w", err)
	}
	defer pool.Close()

	mux := http.NewServeMux()
	httpserver.RegisterHealth(mux, "mock-provider")
	mockprovider.New(mockprovider.Options{Pool: pool, Config: cfg, Logger: logger}).Register(mux)

	logger.Info("mock provider configured",
		"rate_limit_per_second", cfg.RateLimit, "admin", cfg.Admin, "chaos_seed", cfg.ChaosSeed,
		"chaos_5xx", cfg.Chaos5xxRate, "chaos_429", cfg.Chaos429Rate,
		"chaos_permanent", cfg.ChaosPermanentRate, "chaos_drop_after_accept", cfg.ChaosDropAfterAcceptRate)
	return httpserver.Run(ctx, logger, cfg.HTTPAddr, mux)
}
