package ratelimit

import (
	"context"
	"sync"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

// starter runs Wait in a goroutine and records the fake time of each start.
type starter struct {
	t      *testing.T
	clock  *FakeClock
	p      *Pacer
	mu     sync.Mutex
	starts []time.Time
}

func newStarter(t *testing.T, max float64) *starter {
	c := NewFakeClock(t0)
	return &starter{t: t, clock: c, p: New(c, max)}
}

// start performs one Wait, advancing the fake clock as far as it needs.
func (s *starter) start() time.Time {
	s.t.Helper()
	done := make(chan error, 1)
	go func() { done <- s.p.Wait(context.Background()) }()
	for {
		select {
		case err := <-done:
			if err != nil {
				s.t.Fatal(err)
			}
			now := s.clock.Now()
			s.mu.Lock()
			s.starts = append(s.starts, now)
			s.mu.Unlock()
			return now
		default:
		}
		if s.clock.BlockUntilWaiters(1, time.Millisecond) {
			s.clock.AdvanceToNextWaiter()
		}
	}
}

// maxInWindow is the largest number of starts in any half-open window of length w.
func maxInWindow(starts []time.Time, w time.Duration) int {
	best := 0
	for i := range starts {
		n := 0
		for j := i; j < len(starts) && starts[j].Sub(starts[i]) < w; j++ {
			n++
		}
		best = max(best, n)
	}
	return best
}

func TestPacer_FirstStartIsImmediateThenSpacedByTheInterval(t *testing.T) {
	s := newStarter(t, 100)
	if got := s.start(); !got.Equal(t0) {
		t.Fatalf("first start at %v, want immediately", got.Sub(t0))
	}
	for i := 1; i <= 5; i++ {
		if got := s.start(); got.Sub(t0) != time.Duration(i)*10*time.Millisecond {
			t.Fatalf("start %d at %v, want %v", i, got.Sub(t0), time.Duration(i)*10*time.Millisecond)
		}
	}
}

func TestPacer_NeverMoreThanTheRateInAnyOneSecondWindow(t *testing.T) {
	s := newStarter(t, 100)
	for i := 0; i < 350; i++ {
		s.start()
	}
	if got := maxInWindow(s.starts, time.Second); got != 100 {
		t.Errorf("max starts in a 1s window = %d, want exactly 100", got)
	}
}

func TestPacer_BurstIsOneEvenAfterIdleTime(t *testing.T) {
	s := newStarter(t, 100)
	s.start()
	s.clock.Advance(10 * time.Second) // a long idle period must not bank tokens
	a := s.start()
	b := s.start()
	if !a.Equal(t0.Add(10 * time.Second)) {
		t.Errorf("after idle the first start is immediate, got %v", a.Sub(t0))
	}
	if b.Sub(a) != 10*time.Millisecond {
		t.Errorf("second start after idle came %v later, want 10ms (burst 1)", b.Sub(a))
	}
}

func TestPacer_ThrottleHalvesTheRateDownToTheFloor(t *testing.T) {
	s := newStarter(t, 100)
	want := []float64{50, 25, 12.5, 10, 10}
	for i, w := range want {
		s.p.Throttled()
		if got := s.p.Rate(); got != w {
			t.Fatalf("after %d throttles rate = %v, want %v", i+1, got, w)
		}
	}
}

func TestPacer_ThrottleSpacesTheNextStartAtTheNewInterval(t *testing.T) {
	s := newStarter(t, 100)
	a := s.start()
	s.p.Throttled() // 50/s → 20ms
	b := s.start()
	if b.Sub(a) != 20*time.Millisecond {
		t.Errorf("start after a 429 came %v after the previous one, want 20ms", b.Sub(a))
	}
}

func TestPacer_WorkQueuedDuringAThrottleIsNotReleasedInABurst(t *testing.T) {
	s := newStarter(t, 100)
	s.start()
	for i := 0; i < 4; i++ {
		s.p.Throttled() // 10/s
	}
	var starts []time.Time
	for i := 0; i < 10; i++ {
		starts = append(starts, s.start())
	}
	for i := 1; i < len(starts); i++ {
		if gap := starts[i].Sub(starts[i-1]); gap < 100*time.Millisecond {
			t.Fatalf("starts %d and %d are %v apart, want ≥100ms at 10/s", i-1, i, gap)
		}
	}
}

func TestPacer_RecoversTenPerSecondEveryFiveSecondsUpToTheMax(t *testing.T) {
	s := newStarter(t, 100)
	s.p.Throttled() // 50
	steps := []struct {
		after time.Duration
		want  float64
	}{
		{4999 * time.Millisecond, 50},
		{time.Millisecond, 60},
		{5 * time.Second, 70},
		{15 * time.Second, 100},
		{time.Minute, 100},
	}
	for _, st := range steps {
		s.clock.Advance(st.after)
		if got := s.p.Rate(); got != st.want {
			t.Fatalf("rate = %v, want %v", got, st.want)
		}
	}
}

func TestPacer_ThrottleRestartsTheRecoveryClock(t *testing.T) {
	s := newStarter(t, 100)
	s.p.Throttled() // 50
	s.clock.Advance(4 * time.Second)
	s.p.Throttled() // 25, recovery counts from here
	s.clock.Advance(4 * time.Second)
	if got := s.p.Rate(); got != 25 {
		t.Errorf("rate = %v, want 25 (no step 4s after the last 429)", got)
	}
	s.clock.Advance(time.Second)
	if got := s.p.Rate(); got != 35 {
		t.Errorf("rate = %v, want 35", got)
	}
}

func TestPacer_MaxBelowFloorIsNeverExceeded(t *testing.T) {
	s := newStarter(t, 5)
	s.p.Throttled()
	if got := s.p.Rate(); got != 5 {
		t.Errorf("with max 5 the floor is 5, got %v", got)
	}
	for i := 0; i < 20; i++ {
		s.start()
	}
	if got := maxInWindow(s.starts, time.Second); got > 5 {
		t.Errorf("%d starts in a second, max 5", got)
	}
}

func TestPacer_NeverExceedsTheMaxWhileRecovering(t *testing.T) {
	s := newStarter(t, 100)
	s.p.Throttled()
	for i := 0; i < 3000; i++ {
		s.start()
		if i%400 == 0 {
			s.p.Throttled()
		}
	}
	if got := maxInWindow(s.starts, time.Second); got > 100 {
		t.Errorf("%d starts in a 1s window", got)
	}
}

func TestPacer_WaitReturnsOnContextCancelAndRecordsNothing(t *testing.T) {
	c := NewFakeClock(t0)
	p := New(c, 100)
	if err := p.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- p.Wait(ctx) }()
	if !c.BlockUntilWaiters(1, time.Second) {
		t.Fatal("Wait did not park")
	}
	cancel()
	if err := <-done; err == nil {
		t.Fatal("expected a context error")
	}
	// The cancelled wait used nothing: the next start is still at +10ms.
	c.Advance(10 * time.Millisecond)
	if err := p.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := c.Now().Sub(t0); got != 10*time.Millisecond {
		t.Errorf("start at %v, want 10ms", got)
	}
}

func TestPacer_ThrottleWhileWaitingPushesTheParkedStartOut(t *testing.T) {
	c := NewFakeClock(t0)
	p := New(c, 100)
	_ = p.Wait(context.Background())
	done := make(chan error, 1)
	go func() { done <- p.Wait(context.Background()) }()
	if !c.BlockUntilWaiters(1, time.Second) {
		t.Fatal("Wait did not park")
	}
	p.Throttled() // now 20ms after the last start
	c.Advance(10 * time.Millisecond)
	select {
	case err := <-done:
		t.Fatalf("the parked start must honour the slower rate (err %v)", err)
	case <-time.After(50 * time.Millisecond):
	}
	c.Advance(10 * time.Millisecond)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := c.Now().Sub(t0); got != 20*time.Millisecond {
		t.Errorf("start at %v, want 20ms", got)
	}
}
