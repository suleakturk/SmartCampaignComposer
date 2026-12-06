// Package dispatch runs one dispatcher per channel: it takes the channel's
// advisory lock, keeps it alive with a heartbeat, claims due deliveries, paces
// the starts of HTTP requests and records their results (ARCHITECTURE §7.1,
// §7.2).
package dispatch

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"smartcampaigncomposer/internal/delivery"
	"smartcampaigncomposer/internal/ratelimit"
)

// Default timings (ARCHITECTURE §7.1, §7.2). They are fixed by design and
// documented rather than configurable; tests inject shorter ones.
const (
	DefaultIdlePoll  = 500 * time.Millisecond
	DefaultLockRetry = 2 * time.Second
	// HandoverMargin is added to the longest delay of the previous owner to
	// form the handover grace (see Timings.HandoverGrace).
	HandoverMargin = time.Second
	// ReservationTTL bounds the time from a pre-send to the start of its
	// request: a reservation that has not passed the pacer and the start gate
	// by then is taken back instead of sent. It covers the longest pacer wait
	// (one interval at the lowest rate, at most StartWindow) plus one window
	// of the gate. It is a code constant, the same for every worker, so a new
	// owner knows the previous owner's bound without knowing its settings.
	ReservationTTL = 2 * ratelimit.StartWindow
	// dbTimeout bounds every transaction the dispatcher runs.
	dbTimeout = 10 * time.Second
)

// Timings are the dispatcher's intervals.
type Timings struct {
	// IdlePoll is how long the dispatcher waits before claiming again when
	// nothing was due.
	IdlePoll time.Duration
	// LockRetry is how often a dispatcher without the lock tries to take it.
	LockRetry time.Duration
	// HeartbeatInterval and HeartbeatTimeout drive the lock heartbeat.
	HeartbeatInterval time.Duration
	HeartbeatTimeout  time.Duration
	// HandoverGrace is how long a new lock owner waits before its first
	// claim. Pre-sends run on the lock session, so the previous owner commits
	// none after it lost the lock; it can still start requests it reserved
	// before, but only within ReservationTTL of their pre-send. The grace
	// covers that bound and, as before, the previous owner's heartbeat
	// detection (see DefaultTimings and ARCHITECTURE §7.1).
	HandoverGrace time.Duration
}

// DefaultTimings derives the timings from the configured heartbeat:
// HandoverGrace = max(heartbeat interval + timeout, ReservationTTL) +
// HandoverMargin. Only the ReservationTTL term is needed for the guarantee;
// the heartbeat term is kept so the grace never shrinks below what it was.
func DefaultTimings(heartbeatInterval, heartbeatTimeout time.Duration) Timings {
	return Timings{
		IdlePoll:          DefaultIdlePoll,
		LockRetry:         DefaultLockRetry,
		HeartbeatInterval: heartbeatInterval,
		HeartbeatTimeout:  heartbeatTimeout,
		HandoverGrace:     max(heartbeatInterval+heartbeatTimeout, ReservationTTL) + HandoverMargin,
	}
}

// Observer receives the dispatcher's operational signals (metrics, readiness).
// Methods are called from the dispatcher's goroutines and must be quick and
// safe for concurrent use. A nil Observer is allowed.
type Observer interface {
	// Tick says a dispatcher loop is alive (called at least every few seconds).
	Tick(channel string)
	// LockHeld reports a change of lock ownership.
	LockHeld(channel string, held bool)
	// LimiterRate reports the pacer's current rate in requests per second.
	LimiterRate(channel string, rate float64)
	// Attempt reports a recorded send attempt (class is a delivery.Class).
	Attempt(channel, class string, latency time.Duration)
	// RetryAfterClamped reports a Retry-After larger than the allowed maximum.
	RetryAfterClamped(channel string)
}

type noObserver struct{}

func (noObserver) Tick(string)                           {}
func (noObserver) LockHeld(string, bool)                 {}
func (noObserver) LimiterRate(string, float64)           {}
func (noObserver) Attempt(string, string, time.Duration) {}
func (noObserver) RetryAfterClamped(string)              {}

// Config configures a Dispatcher.
type Config struct {
	Channel         string
	WorkerID        string
	DatabaseURL     string // for the dedicated lock connection
	Pool            *pgxpool.Pool
	ProviderBaseURL string
	Policy          delivery.Policy
	// RateLimit is the start gate's limit: at most this many request starts
	// in any window of ratelimit.StartWindow (1.05 s). At most 100.
	RateLimit   int
	Concurrency int
	ClaimBatch  int
	SendTimeout time.Duration
	Timings     Timings
	// Clock drives the pacer, the start gate and reservation expiry; nil
	// means the wall clock.
	Clock  ratelimit.Clock
	Logger *slog.Logger
	// Observer receives metrics and liveness signals; nil means none.
	Observer Observer
	// Jitter returns a random duration in [0, n]; nil means math/rand.
	Jitter func(time.Duration) time.Duration
	// HTTPClient overrides the provider HTTP client (tests).
	HTTPClient interface {
		Do(*http.Request) (*http.Response, error)
	}
}

// Dispatcher is one channel's dispatcher. Its pacer and start gate belong to
// the channel and live as long as the dispatcher, across lock episodes.
type Dispatcher struct {
	cfg    Config
	client *providerClient
	logger *slog.Logger
	owner  atomic.Bool
	pacer  *ratelimit.Pacer
	gate   *ratelimit.Gate
}

// New builds a dispatcher.
func New(cfg Config) *Dispatcher {
	if cfg.Clock == nil {
		cfg.Clock = ratelimit.RealClock{}
	}
	if cfg.Observer == nil {
		cfg.Observer = noObserver{}
	}
	if cfg.Jitter == nil {
		cfg.Jitter = func(n time.Duration) time.Duration {
			if n <= 0 {
				return 0
			}
			return time.Duration(rand.Int64N(int64(n) + 1)) //nolint:gosec // retry jitter, not security
		}
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	logger = logger.With("channel", cfg.Channel, "worker_id", cfg.WorkerID)
	client := newProviderClient(cfg.ProviderBaseURL, cfg.Concurrency)
	if cfg.HTTPClient != nil {
		client.http = cfg.HTTPClient
	}
	return &Dispatcher{
		cfg: cfg, client: client, logger: logger,
		// The pacer spaces starts at the gate's average rate, so the gate is
		// a cap that rarely has to hold anyone back.
		pacer: ratelimit.New(cfg.Clock, float64(cfg.RateLimit)/ratelimit.StartWindow.Seconds()),
		gate:  ratelimit.NewGate(cfg.Clock, cfg.RateLimit, ratelimit.StartWindow),
	}
}

// Owner reports whether the dispatcher currently holds the channel lock.
func (d *Dispatcher) Owner() bool { return d.owner.Load() }

// Run competes for the channel lock until ctx ends. While it owns the lock it
// dispatches. It returns after every request it started has been recorded and
// its unstarted leases have been handed back.
func (d *Dispatcher) Run(ctx context.Context) error {
	for {
		d.cfg.Observer.Tick(d.cfg.Channel)
		conn, err := tryLock(ctx, d.cfg.DatabaseURL, d.cfg.WorkerID, d.cfg.Channel)
		switch {
		case err != nil && ctx.Err() == nil:
			d.logger.Warn("dispatch lock attempt failed", "err", err)
		case conn != nil:
			d.own(ctx, newSession(conn))
		}
		if ctx.Err() != nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(d.cfg.Timings.LockRetry):
		}
	}
}

// own dispatches while the lock is held.
func (d *Dispatcher) own(ctx context.Context, s *session) {
	owned, lose := context.WithCancelCause(ctx)
	defer lose(nil)
	d.owner.Store(true)
	d.cfg.Observer.LockHeld(d.cfg.Channel, true)
	defer func() {
		d.owner.Store(false)
		d.cfg.Observer.LockHeld(d.cfg.Channel, false)
	}()
	d.logger.Info("dispatch lock acquired", "handover_grace", d.cfg.Timings.HandoverGrace)

	hbDone := make(chan struct{})
	go func() {
		defer close(hbDone)
		d.heartbeat(owned, s, lose)
	}()

	leftover := d.dispatch(owned, s, lose)

	// The loop has stopped and every request it started is recorded. Make
	// sure the heartbeat is done with the session before it is unlocked.
	lose(nil)
	<-hbDone
	cause := context.Cause(owned)
	if errors.Is(cause, errLockLost) {
		d.logger.Warn("dispatch lock lost; stopped starting requests", "cause", cause)
	}

	releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), dbTimeout)
	defer cancel()
	if n, err := delivery.ReleaseLeases(releaseCtx, d.cfg.Pool, leftover); err != nil {
		d.logger.Error("could not hand back unstarted leases; they return when the lease expires", "err", err, "rows", len(leftover))
	} else if len(leftover) > 0 {
		d.logger.Info("handed back unstarted leases", "released", n, "held", len(leftover))
	}
	unlock(releaseCtx, s.conn, d.cfg.Channel)
	d.logger.Info("dispatch lock released")
}

func (d *Dispatcher) heartbeat(owned context.Context, s *session, lose context.CancelCauseFunc) {
	t := time.NewTicker(d.cfg.Timings.HeartbeatInterval)
	defer t.Stop()
	for {
		select {
		case <-owned.Done():
			return
		case <-t.C:
		}
		busy, err := s.heartbeat(owned, d.cfg.Channel, d.cfg.Timings.HeartbeatTimeout)
		switch {
		case busy:
			// A transaction holds the session; its outcome decides.
		case err != nil:
			if owned.Err() == nil {
				lose(errors.Join(errLockLost, err))
			}
			return
		}
	}
}

// loseIfSessionGone reports the lock as lost when a transaction on the lock
// session failed because the session itself is gone.
func (d *Dispatcher) loseIfSessionGone(s *session, lose context.CancelCauseFunc, op string, err error) bool {
	if !s.closed() {
		return false
	}
	lose(fmt.Errorf("%w: %s on the lock session failed: %w", errLockLost, op, err))
	return true
}

// dispatch is the dispatch loop: claim, pre-send on the lock session, pacer,
// then one sender goroutine per request, which waits for the start gate and
// starts the request. It returns the claimed rows that never got a pre-send.
func (d *Dispatcher) dispatch(owned context.Context, s *session, lose context.CancelCauseFunc) (leftover []delivery.Delivery) {
	isOwned := func() bool { return owned.Err() == nil }

	// A new owner waits out the previous owner's bound first.
	select {
	case <-owned.Done():
		return nil
	case <-time.After(d.cfg.Timings.HandoverGrace):
	}

	sem := make(chan struct{}, d.cfg.Concurrency)
	var senders sync.WaitGroup
	defer senders.Wait() // every started request is recorded before we return

	var buf []delivery.Delivery
	for owned.Err() == nil {
		d.cfg.Observer.Tick(d.cfg.Channel)
		d.cfg.Observer.LimiterRate(d.cfg.Channel, d.pacer.Rate())
		if len(buf) <= d.cfg.ClaimBatch/2 {
			claimCtx, cancel := context.WithTimeout(owned, dbTimeout)
			rows, err := delivery.Claim(claimCtx, s, d.cfg.Channel, d.cfg.WorkerID, d.cfg.ClaimBatch-len(buf), d.cfg.Policy.Lease)
			cancel()
			if err != nil && owned.Err() == nil && !d.loseIfSessionGone(s, lose, "claim", err) {
				d.logger.Error("claim failed", "err", err)
			}
			buf = append(buf, rows...)
		}
		if owned.Err() != nil {
			break
		}
		if len(buf) == 0 {
			select {
			case <-owned.Done():
			case <-time.After(d.cfg.Timings.IdlePoll):
			}
			continue
		}

		select {
		case sem <- struct{}{}:
		case <-owned.Done():
			return buf
		}
		row := buf[0]
		buf = buf[1:]

		// The reservation's clock starts before the pre-send, so its expiry
		// is never later than ReservationTTL after the commit.
		expires := d.cfg.Clock.Now().Add(ReservationTTL)
		preCtx, cancel := context.WithTimeout(context.WithoutCancel(owned), dbTimeout)
		pre, err := delivery.PreSend(preCtx, s, row, d.cfg.Policy, isOwned)
		cancel()
		switch {
		case err != nil:
			<-sem
			d.releaseAfterFailedPreSend(owned, row, err)
			if d.loseIfSessionGone(s, lose, "pre-send", err) {
				return buf
			}
			continue
		case pre.Lost:
			<-sem
			if owned.Err() != nil {
				leftover = append(leftover, row) // still leased by us: hand back
				return append(leftover, buf...)
			}
			continue
		case !pre.Proceed:
			<-sem
			d.logger.Info("delivery closed before sending", "delivery_id", row.ID,
				"status", pre.Status, "final_reason", pre.FinalReason)
			continue
		}

		res := pre.Reservation
		if err := d.pacer.Wait(owned); err != nil || owned.Err() != nil {
			<-sem
			d.abandon(owned, res, "stopped while waiting for the pacer")
			return buf
		}

		senders.Add(1)
		go func() {
			defer senders.Done()
			defer func() { <-sem }()
			d.launch(owned, res, expires)
		}()
	}
	return buf
}

// launch prepares the request, waits for the start gate and starts the
// request, or takes the reservation back if the dispatcher stops or the
// reservation expires first. Nothing but Start and the request itself
// follows the gate.
func (d *Dispatcher) launch(owned context.Context, res *delivery.Reservation, expires time.Time) {
	req, prepErr := d.client.prepare(res.Delivery)
	if prepErr == nil {
		if _, err := d.gate.Wait(owned, expires); err != nil {
			d.abandon(owned, res, "start gate: "+err.Error())
			return
		}
	}
	if !res.Start() {
		return // settled elsewhere; never send
	}
	if prepErr != nil {
		// No request was built, so none was sent; record the attempt as a
		// retryable failure so the attempt budget still ends it.
		d.record(owned, res, delivery.Result{Class: delivery.ClassRetryable, ErrorCode: "encode_error", Error: prepErr.Error()})
		return
	}
	sendCtx, cancel := context.WithTimeout(context.WithoutCancel(owned), d.cfg.SendTimeout)
	result := d.client.do(sendCtx, req)
	cancel()
	d.record(owned, res, result)
}

// abandon takes back a reservation whose request never started.
func (d *Dispatcher) abandon(owned context.Context, res *delivery.Reservation, why string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(owned), dbTimeout)
	defer cancel()
	out, err := res.Undo(ctx, d.cfg.Pool)
	attrs := []any{"delivery_id", res.Delivery.ID, "attempt", res.AttemptNo, "reason", why}
	switch {
	case err != nil:
		d.logger.Error("could not take back an unstarted attempt; it returns when its lease expires and counts as ambiguous",
			append(attrs, "err", err)...)
	case out.Done:
		d.logger.Info("unstarted attempt taken back", append(attrs, "status", out.Status, "final_reason", out.FinalReason)...)
	}
}

// releaseAfterFailedPreSend returns a row whose pre-send failed at once
// instead of leaving it leased until its lease expires.
func (d *Dispatcher) releaseAfterFailedPreSend(owned context.Context, row delivery.Delivery, preErr error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(owned), dbTimeout)
	defer cancel()
	out, err := delivery.ReleaseAfterFailedPreSend(ctx, d.cfg.Pool, row)
	if err != nil {
		d.logger.Error("pre-send failed and the row could not be released; it returns when its lease expires",
			"delivery_id", row.ID, "pre_send_err", preErr, "err", err)
		return
	}
	d.logger.Warn("pre-send failed; row released", "delivery_id", row.ID, "err", preErr,
		"released", out.Done, "status", out.Status)
}

// record writes the result of a started attempt, fenced by the lease token.
// It deliberately ignores the loss of the lock or a shutdown: a request that
// has started is recorded.
func (d *Dispatcher) record(owned context.Context, res *delivery.Reservation, r delivery.Result) {
	if r.Class == delivery.ClassThrottled {
		d.pacer.Throttled()
		d.logger.Warn("provider throttled; pacer slowed down", "rate", d.pacer.Rate())
		d.cfg.Observer.LimiterRate(d.cfg.Channel, d.pacer.Rate())
	}
	d.cfg.Observer.Attempt(d.cfg.Channel, string(r.Class), r.Latency)
	row := res.Delivery
	finCtx, cancel := context.WithTimeout(context.WithoutCancel(owned), dbTimeout)
	defer cancel()
	out, err := delivery.Finish(finCtx, d.cfg.Pool, row, res.AttemptNo, r, d.cfg.Policy, d.cfg.Jitter)
	attrs := []any{"delivery_id", row.ID, "attempt", res.AttemptNo, "class", r.Class,
		"http_status", r.HTTPStatus, "error_code", r.ErrorCode, "latency_ms", r.Latency.Milliseconds()}
	switch {
	case err != nil:
		d.logger.Error("could not record attempt result; the lease will expire and the attempt counts as ambiguous",
			append(attrs, "err", err)...)
	case out.Lost:
		d.logger.Warn("attempt finished after the lease was lost; only the attempt record was written", attrs...)
	default:
		if out.Decision.Clamped {
			d.cfg.Observer.RetryAfterClamped(d.cfg.Channel)
			d.logger.Warn("retry_after_clamped", append(attrs, "retry_after_max", d.cfg.Policy.RetryAfterMax)...)
		}
		attrs = append(attrs, "status", out.Decision.Status)
		if out.Decision.FinalReason != "" {
			attrs = append(attrs, "final_reason", out.Decision.FinalReason)
		} else {
			attrs = append(attrs, "next_attempt_at", out.Decision.NextAttempt)
		}
		d.logger.Info("delivery attempt recorded", attrs...)
	}
}
