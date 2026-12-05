package dispatch

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"smartcampaigncomposer/internal/delivery"
)

// Maintenance intervals (ARCHITECTURE §7.7.1, §5). Every worker runs these
// jobs whether or not it owns a dispatch lock; they are idempotent.
const (
	DefaultSweepInterval  = 10 * time.Second
	DefaultFinishInterval = 5 * time.Second
)

// RunMaintenance runs the deadline sweeper and the campaign finisher until
// ctx ends. The sweeper tick also logs the queue depth.
func RunMaintenance(ctx context.Context, pool *pgxpool.Pool, sweepEvery, finishEvery time.Duration, logger *slog.Logger) {
	sweep := time.NewTicker(sweepEvery)
	defer sweep.Stop()
	finish := time.NewTicker(finishEvery)
	defer finish.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-sweep.C:
			c, cancel := context.WithTimeout(ctx, dbTimeout)
			if n, err := delivery.SweepDeadlines(c, pool); err != nil {
				logger.Error("deadline sweep failed", "err", err)
			} else if n > 0 {
				logger.Info("deadline sweep failed overdue deliveries", "final_reason", delivery.ReasonRetryDeadlineExceeded, "count", n)
			}
			if depth, err := delivery.QueueDepth(c, pool); err == nil {
				logger.Info("queue depth", "depth", depth)
			}
			cancel()
		case <-finish.C:
			c, cancel := context.WithTimeout(ctx, dbTimeout)
			unknown, done, err := delivery.FinishCampaigns(c, pool)
			cancel()
			switch {
			case err != nil:
				logger.Error("campaign finisher failed", "err", err)
			default:
				if unknown > 0 {
					logger.Warn("cancelled deliveries with unknown outcome closed", "final_reason", delivery.ReasonCancelledOutcomeUnknown, "count", unknown)
				}
				for _, id := range done {
					logger.Info("campaign completed", "campaign_id", id)
				}
			}
		}
	}
}
