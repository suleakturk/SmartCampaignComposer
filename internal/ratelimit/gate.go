package ratelimit

import (
	"context"
	"errors"
	"sync"
	"time"
)

// ErrExpired is returned by Gate.Wait when the deadline passes before a start
// is admitted.
var ErrExpired = errors.New("ratelimit: start deadline passed before admission")

// StartMargin is added to the one-second window of the start gate. The gate
// admits at most limit starts in any window of 1s + StartMargin, so it keeps
// a provider that counts arrivals in a sliding 1-second window at or below
// limit as long as the delay between the gate and the provider's arrival
// varies by less than StartMargin (ARCHITECTURE §7.2). It costs
// StartMargin/(1s+StartMargin) of the throughput: 100 starts per 1.05 s is
// about 95.2 per second.
const StartMargin = 50 * time.Millisecond

// StartWindow is the gate's window.
const StartWindow = time.Second + StartMargin

// Gate is a sliding-window log: it admits at most limit calls in any
// half-open window of length window, measured on the times it records. It is
// the hard cap right before an HTTP request starts; the Pacer in front of it
// spaces requests out, the Gate makes the count exact no matter how sender
// goroutines are scheduled. Wait may be called from many goroutines.
type Gate struct {
	clock  Clock
	window time.Duration

	mu    sync.Mutex
	times []time.Time // ring of the last len(times) admissions
	head  int         // oldest admission once the ring is full
	count int
}

// NewGate returns a gate admitting limit starts per window.
func NewGate(clock Clock, limit int, window time.Duration) *Gate {
	if limit <= 0 || window <= 0 {
		panic("ratelimit: gate limit and window must be positive")
	}
	return &Gate{clock: clock, window: window, times: make([]time.Time, limit)}
}

// Wait blocks until a start is admitted, records it and returns its time. If
// ctx ends first it returns the context's error, and if the gate's clock
// reaches deadline first (a zero deadline means none) it returns ErrExpired;
// in both cases nothing is recorded.
func (g *Gate) Wait(ctx context.Context, deadline time.Time) (time.Time, error) {
	for {
		if err := ctx.Err(); err != nil {
			return time.Time{}, err
		}
		g.mu.Lock()
		now := g.clock.Now()
		if !deadline.IsZero() && !now.Before(deadline) {
			g.mu.Unlock()
			return time.Time{}, ErrExpired
		}
		if g.count < len(g.times) {
			g.times[(g.head+g.count)%len(g.times)] = now
			g.count++
			g.mu.Unlock()
			return now, nil
		}
		free := g.times[g.head].Add(g.window)
		if !now.Before(free) {
			g.times[g.head] = now
			g.head = (g.head + 1) % len(g.times)
			g.mu.Unlock()
			return now, nil
		}
		g.mu.Unlock()

		wake := free
		if !deadline.IsZero() && deadline.Before(wake) {
			wake = deadline
		}
		select {
		case <-ctx.Done():
			return time.Time{}, ctx.Err()
		case <-g.clock.After(wake.Sub(now)):
			// Re-check: another waiter may have taken the slot, or the
			// deadline has come.
		}
	}
}
