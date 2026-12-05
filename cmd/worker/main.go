// Command worker runs the per-channel delivery dispatchers.
//
// Phase 0: loads and validates configuration (fail fast) and serves
// GET /healthz. Dispatching arrives in Phase 4.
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
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil)).With("service", "worker")
	if err := run(logger); err != nil {
		logger.Error("worker exited with error", "err", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg, err := config.LoadWorker(config.FromEnv)
	if err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}
	logger.Info("configuration loaded",
		"addr", cfg.HTTPAddr,
		"rate_limit_per_channel", cfg.RateLimitPerChannel,
		"max_attempts_total", cfg.MaxAttemptsTotal,
		"delivery_deadline", cfg.DeliveryDeadline,
	)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	mux := http.NewServeMux()
	httpserver.RegisterHealth(mux, "worker")
	return httpserver.Run(ctx, logger, cfg.HTTPAddr, mux)
}
