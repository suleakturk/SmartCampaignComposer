// Command worker runs the per-channel delivery dispatchers and the
// maintenance jobs (deadline sweeper, campaign finisher). See
// internal/dispatch and internal/delivery.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"smartcampaigncomposer/internal/config"
	"smartcampaigncomposer/internal/delivery"
	"smartcampaigncomposer/internal/dispatch"
	"smartcampaigncomposer/internal/health"
	"smartcampaigncomposer/internal/httpserver"
	"smartcampaigncomposer/internal/store"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil)).With("service", "worker")
	if err := run(logger); err != nil {
		logger.Error("worker exited with error", "err", err)
		os.Exit(1)
	}
}

// loopStaleAfter is how long a dispatcher loop may go without a tick before
// the worker reports itself not ready. The longest legitimate pause is the
// handover grace or one send timeout, both far below this.
const loopStaleAfter = 15 * time.Second

func workerID() string {
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "worker"
	}
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return host + "-" + hex.EncodeToString(b)
}

func run(logger *slog.Logger) error {
	cfg, err := config.LoadWorker(config.FromEnv)
	if err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}
	id := workerID()
	logger = logger.With("worker_id", id)
	logger.Info("configuration loaded",
		"addr", cfg.HTTPAddr,
		"rate_limit_per_channel", cfg.RateLimitPerChannel,
		"max_attempts_total", cfg.MaxAttemptsTotal,
		"delivery_deadline", cfg.DeliveryDeadline,
	)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := store.OpenPool(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("connect to database: %w", err)
	}
	defer pool.Close()

	metrics := health.NewMetrics(pool)
	channels := []string{"sms", "email"}
	timings := dispatch.DefaultTimings(cfg.LockHeartbeatInterval, cfg.LockHeartbeatTimeout)
	var wg sync.WaitGroup
	for _, ch := range channels {
		d := dispatch.New(dispatch.Config{
			Channel:         ch,
			WorkerID:        id,
			DatabaseURL:     cfg.DatabaseURL,
			Pool:            pool,
			ProviderBaseURL: cfg.ProviderBaseURL,
			Policy:          delivery.PolicyFromConfig(cfg),
			RateLimit:       cfg.RateLimitPerChannel,
			Concurrency:     cfg.DispatchConcurrency,
			ClaimBatch:      cfg.ClaimBatch,
			SendTimeout:     cfg.SendTimeout,
			Timings:         timings,
			Logger:          logger,
			Observer:        metrics,
		})
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = d.Run(ctx)
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		dispatch.RunMaintenance(ctx, pool, dispatch.DefaultSweepInterval, dispatch.DefaultFinishInterval, logger)
	}()

	mux := http.NewServeMux()
	httpserver.RegisterHealth(mux, "worker")
	// Ready: database reachable and both dispatcher loops running. Holding a
	// channel lock is not required; a standby worker is ready.
	mux.HandleFunc("GET /readyz", health.ReadyHandler(health.DatabaseCheck(pool), health.LoopsCheck(metrics, channels, loopStaleAfter)))
	mux.Handle("GET /metrics", metrics.Handler())
	serveErr := httpserver.Run(ctx, logger, cfg.HTTPAddr, mux)

	// Dispatchers finish their started requests and hand back unstarted
	// leases before the pool closes.
	stop()
	wg.Wait()
	logger.Info("worker stopped")
	return serveErr
}
