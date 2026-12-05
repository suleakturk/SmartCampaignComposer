// Command api serves the Smart Campaign Composer HTTP API.
//
// Phase 0: loads and validates configuration (fail fast) and serves
// GET /healthz. Campaign, LLM and readiness endpoints arrive in later phases.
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
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil)).With("service", "api")
	if err := run(logger); err != nil {
		logger.Error("api exited with error", "err", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg, err := config.LoadAPI(config.FromEnv)
	if err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}
	logger.Info("configuration loaded", "addr", cfg.HTTPAddr, "llm", cfg.LLM)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	mux := http.NewServeMux()
	httpserver.RegisterHealth(mux, "api")
	return httpserver.Run(ctx, logger, cfg.HTTPAddr, mux)
}
