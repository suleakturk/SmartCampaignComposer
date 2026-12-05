package ratelimit

import (
	"context"
	"errors"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// maxInWindow is the largest number of times in any half-open window w.
func maxIn(times []time.Time, w time.Duration) int {
	sort.Slice(times, func(i, j int) bool { return times[i].Before(times[j]) })
	best := 0
	for i := range times {
		n := 0
		for j := i; j < len(times) && times[j].Sub(times[i]) < w; j++ {
			n++
		}
		best = max(best, n)
	}
	return best
}

// drive runs total concurrent Wait calls to completion on the fake clock and
// returns the admission times. It advances the clock only when every caller
// is either admitted or parked, so the order of goroutines cannot matter.
func drive(t *testing.T, c *FakeClock, g *Gate, total int, ready func(i int)) []time.Time {
	t.Helper()
	var mu sync.Mutex
	var got []time.Time
	var admitted atomic.Int32
	for i := 0; i < total; i++ {
		go func() {
			if ready != nil {
				ready(i)
			}
			at, err := g.Wait(context.Background(), time.Time{})
			if err != nil {
				t.Error(err)
			}
			mu.Lock()
			got = append(got, at)
			mu.Unlock()
			admitted.Add(1)
		}()
	}
	deadline := time.Now().Add(10 * time.Second)
	for int(admitted.Load()) < total {
		for int(admitted.Load())+c.Waiters() < total {
			if time.Now().After(deadline) {
				t.Fatalf("stuck: %d admitted, %d parked of %d", admitted.Load(), c.Waiters(), total)
			}
			time.Sleep(200 * time.Microsecond)
		}
		if int(admitted.Load()) < total {
			c.AdvanceToNextWaiter()
		}
	}
	mu.Lock()
	defer mu.Unlock()
	return append([]time.Time(nil), got...)
}

func TestGate_NeverAdmitsMoreThanTheLimitInAnyWindow(t *testing.T) {
	c := NewFakeClock(t0)
	g := NewGate(c, 5, time.Second)
	var times []time.Time
	// Callers arrive at irregular moments; some windows are idle.
	gaps := []time.Duration{0, 1, 3, 0, 0, 0, 0, 7, 400, 0, 0, 999, 1, 0, 0, 0, 0, 0, 2000, 0}
	for round := 0; round < 5; round++ {
		for _, gap := range gaps {
			c.Advance(gap * time.Millisecond)
			done := make(chan time.Time, 1)
			go func() {
				at, err := g.Wait(context.Background(), time.Time{})
				if err != nil {
					t.Error(err)
				}
				done <- at
			}()
			for {
				select {
				case at := <-done:
					times = append(times, at)
				default:
					if c.BlockUntilWaiters(1, 20*time.Millisecond) {
						c.AdvanceToNextWaiter()
					}
					continue
				}
				break
			}
		}
	}
	if n := maxIn(times, time.Second); n > 5 {
		t.Fatalf("%d admissions in a 1s window, limit 5", n)
	}
	// Tight: the 6th admission after a full window waits for exactly the
	// oldest one plus the window.
	for i := 5; i < len(times); i++ {
		if times[i].Sub(times[i-5]) < time.Second {
			t.Fatalf("admission %d is %v after admission %d", i, times[i].Sub(times[i-5]), i-5)
		}
	}
}

// Many sender goroutines pile up at the gate at once (as after a pause): the
// gate may let a full window through at the same instant, but never more.
func TestGate_AccumulatedGoroutinesNeverExceedTheWindow(t *testing.T) {
	c := NewFakeClock(t0)
	g := NewGate(c, 5, time.Second)
	times := drive(t, c, g, 43, nil)
	if len(times) != 43 {
		t.Fatalf("%d admitted", len(times))
	}
	if n := maxIn(times, time.Second); n != 5 {
		t.Errorf("max %d in a window, want exactly the limit 5", n)
	}
	sort.Slice(times, func(i, j int) bool { return times[i].Before(times[j]) })
	if last := times[len(times)-1].Sub(t0); last != 8*time.Second {
		t.Errorf("43 admissions at 5 per second end at %v, want 8s", last)
	}

	// After an idle period a second pile-up behaves the same.
	c.Advance(30 * time.Second)
	more := drive(t, c, g, 12, nil)
	if n := maxIn(append(times, more...), time.Second); n > 5 {
		t.Errorf("%d in a window across the pile-ups", n)
	}
}

func TestGate_DefaultWindowKeepsEverySecondAtTheLimit(t *testing.T) {
	c := NewFakeClock(t0)
	g := NewGate(c, 100, StartWindow)
	times := drive(t, c, g, 350, nil)
	if n := maxIn(times, time.Second); n > 100 {
		t.Fatalf("%d in a 1s window", n)
	}
	// The window is 1.05 s: at most 100 starts in any 1.05 s either, which is
	// the margin a provider-side 1 s window gets for arrival jitter.
	if n := maxIn(times, StartWindow); n > 100 {
		t.Fatalf("%d in a %v window", n, StartWindow)
	}
}

func TestGate_CancellationAndDeadlineRecordNothing(t *testing.T) {
	c := NewFakeClock(t0)
	g := NewGate(c, 1, time.Second)
	if _, err := g.Wait(context.Background(), time.Time{}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() { _, err := g.Wait(ctx, time.Time{}); errc <- err }()
	if !c.BlockUntilWaiters(1, time.Second) {
		t.Fatal("did not park")
	}
	cancel()
	if err := <-errc; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}

	go func() { _, err := g.Wait(context.Background(), t0.Add(300*time.Millisecond)); errc <- err }()
	if !c.BlockUntilWaiters(2, time.Second) { // the cancelled waiter's timer is still registered
		t.Fatal("did not park")
	}
	c.Advance(300 * time.Millisecond)
	if err := <-errc; !errors.Is(err, ErrExpired) {
		t.Fatalf("deadline: %v", err)
	}
	if _, err := g.Wait(context.Background(), t0.Add(300*time.Millisecond)); !errors.Is(err, ErrExpired) {
		t.Fatalf("a deadline already past: %v", err)
	}

	// Neither consumed the slot: the next caller is admitted exactly when the
	// first admission leaves the window.
	c.Advance(700 * time.Millisecond)
	at, err := g.Wait(context.Background(), time.Time{})
	if err != nil || !at.Equal(t0.Add(time.Second)) {
		t.Fatalf("admitted at %v (%v), want t0+1s", at.Sub(t0), err)
	}
}
