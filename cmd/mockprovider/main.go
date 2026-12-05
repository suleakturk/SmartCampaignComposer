// Command mockprovider imitates an SMS/email provider.
//
// Phase 0: serves GET /healthz only. Send endpoints, idempotency and chaos
// arrive in Phase 3.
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

	mux := http.NewServeMux()
	httpserver.RegisterHealth(mux, "mock-provider")
	return httpserver.Run(ctx, logger, cfg.HTTPAddr, mux)
}
