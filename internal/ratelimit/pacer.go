package ratelimit

import (
	"context"
	"sync"
	"time"
)

// Adaptation constants (docs/ARCHITECTURE.md §7.2). They are fixed by design
// and not configurable.
const (
	// FloorRate is the lowest rate a 429 can push the pacer to.
	FloorRate = 10.0
	// RecoveryStep is added to the rate every RecoveryInterval without a 429.
	RecoveryStep     = 10.0
	RecoveryInterval = 5 * time.Second
)

// Pacer releases one start at a time, at most rate per second, with a burst
// of one: unused time does not accumulate into a later burst. Every 1-second
// window (half-open) therefore holds at most ceil(rate) starts, and never more
// than max.
//
// A pacer has one caller of Wait (the dispatcher's pacer goroutine); Throttled
// may be called from any goroutine.
type Pacer struct {
	clock Clock
	max   float64
	floor float64

	mu         sync.Mutex
	rate       float64
	lastChange time.Time // last 429 or recovery step
	lastStart  time.Time
	next       time.Time // earliest permitted start
	started    bool
}

// New returns a pacer at its maximum rate (starts per second). A max below
// FloorRate makes max the floor too.
func New(clock Clock, max float64) *Pacer {
	if max <= 0 {
		panic("ratelimit: max rate must be positive")
	}
	now := clock.Now()
	return &Pacer{clock: clock, max: max, floor: min(FloorRate, max), rate: max, lastChange: now, next: now}
}

func interval(rate float64) time.Duration {
	return time.Duration(float64(time.Second) / rate)
}

// recover applies the recovery steps due at now. Callers hold p.mu.
func (p *Pacer) recover(now time.Time) {
	if p.rate >= p.max {
		p.lastChange = now
		return
	}
	steps := int(now.Sub(p.lastChange) / RecoveryInterval)
	if steps <= 0 {
		return
	}
	p.rate = min(p.max, p.rate+float64(steps)*RecoveryStep)
	p.lastChange = p.lastChange.Add(time.Duration(steps) * RecoveryInterval)
	p.reschedule()
}

// reschedule recomputes the next permitted start from the last one at the
// current rate. Callers hold p.mu.
func (p *Pacer) reschedule() {
	if p.started {
		p.next = p.lastStart.Add(interval(p.rate))
	}
}

// Wait blocks until a start is permitted and records it. It returns the
// context's error if ctx ends first; nothing is recorded then.
func (p *Pacer) Wait(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		p.mu.Lock()
		now := p.clock.Now()
		p.recover(now)
		if !now.Before(p.next) {
			p.lastStart = now
			p.started = true
			p.next = now.Add(interval(p.rate))
			p.mu.Unlock()
			return nil
		}
		wait := p.next.Sub(now)
		p.mu.Unlock()

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-p.clock.After(wait):
			// Re-check: a 429 may have pushed next further out meanwhile.
		}
	}
}

// Throttled reports a 429: the rate halves (not below the floor) and the next
// start is pushed out to the new, longer interval after the last one, so the
// work that queued up meanwhile is not released in a burst.
func (p *Pacer) Throttled() {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.clock.Now()
	p.recover(now)
	p.rate = max(p.floor, p.rate/2)
	p.lastChange = now
	p.reschedule()
}

// Rate is the current rate in starts per second.
func (p *Pacer) Rate() float64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.recover(p.clock.Now())
	return p.rate
}
