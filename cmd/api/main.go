// Command api serves the Smart Campaign Composer HTTP API.
//
// It serves the campaign REST/SSE API (internal/httpapi), liveness, readiness,
// delivery health and metrics. The API has no authentication and is for the
// case-study demo only.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"smartcampaigncomposer/internal/campaign"
	"smartcampaigncomposer/internal/config"
	"smartcampaigncomposer/internal/health"
	"smartcampaigncomposer/internal/httpapi"
	"smartcampaigncomposer/internal/httpserver"
	"smartcampaigncomposer/internal/llm/factory"
	"smartcampaigncomposer/internal/store"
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

	provider, err := factory.New(cfg.LLM)
	if err != nil {
		return fmt.Errorf("llm provider: %w", err)
	}
	pool, err := store.OpenPool(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("connect to database: %w", err)
	}
	defer pool.Close()

	metrics := health.NewMetrics(pool)
	svc := campaign.New(campaign.Config{
		Pool: pool, LLM: provider, DeliveryDeadline: cfg.DeliveryDeadline, Logger: logger, Observer: metrics,
	})

	mux := http.NewServeMux()
	httpserver.RegisterHealth(mux, "api")
	httpapi.Mount(mux,
		httpapi.Config{Service: svc, Logger: logger, LLM: cfg.LLM},
		health.ReadyHandler(health.DatabaseCheck(pool), health.MigrationsCheck(pool), health.LLMConfigCheck(cfg.LLM)),
		health.DeliveryHandler(pool),
		metrics.Handler())
	return httpserver.Run(ctx, logger, cfg.HTTPAddr, mux)
}
