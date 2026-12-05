package mockprovider

import (
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

func TestWindow_BoundaryIsHalfOpen(t *testing.T) {
	w := newWindow(3, time.Second)
	for i := 0; i < 3; i++ {
		if !w.admit(ChannelSMS, t0) {
			t.Fatalf("admission %d within the limit was denied", i+1)
		}
	}
	if w.admit(ChannelSMS, t0) {
		t.Error("4th admission at the same instant must be denied")
	}
	if w.admit(ChannelSMS, t0.Add(999*time.Millisecond+999*time.Microsecond)) {
		t.Error("an admission 1ms short of the span still counts")
	}
	if !w.admit(ChannelSMS, t0.Add(time.Second)) {
		t.Error("exactly one span later the first admissions no longer count")
	}
}

func TestWindow_IsSlidingNotFixed(t *testing.T) {
	w := newWindow(2, time.Second)
	// Two admissions late in one calendar second...
	w.admit(ChannelSMS, t0.Add(900*time.Millisecond))
	w.admit(ChannelSMS, t0.Add(950*time.Millisecond))
	// ...must still block a request early in the next one. A fixed window
	// that resets at the second boundary would let it through.
	if w.admit(ChannelSMS, t0.Add(1100*time.Millisecond)) {
		t.Error("sliding window must remember admissions across the second boundary")
	}
	if !w.admit(ChannelSMS, t0.Add(1900*time.Millisecond)) {
		t.Error("the 900ms admission has left the window by 1900ms")
	}
}

func TestWindow_DeniedRequestsAreNotRecorded(t *testing.T) {
	w := newWindow(1, time.Second)
	w.admit(ChannelSMS, t0)
	for i := 1; i <= 50; i++ {
		if w.admit(ChannelSMS, t0.Add(time.Duration(i)*10*time.Millisecond)) {
			t.Fatal("must stay denied inside the span")
		}
	}
	if !w.admit(ChannelSMS, t0.Add(time.Second)) {
		t.Error("denied attempts must not extend the block")
	}
}

func TestWindow_ChannelsAreIndependent(t *testing.T) {
	w := newWindow(1, time.Second)
	if !w.admit(ChannelSMS, t0) || !w.admit(ChannelEmail, t0) {
		t.Error("each channel has its own window")
	}
	if w.admit(ChannelSMS, t0) || w.admit(ChannelEmail, t0) {
		t.Error("each channel is limited on its own")
	}
}

func TestWindow_ReleaseGivesTheSlotBack(t *testing.T) {
	w := newWindow(1, time.Second)
	w.admit(ChannelSMS, t0)
	if w.admit(ChannelSMS, t0) {
		t.Fatal("window should be full")
	}
	w.release(ChannelSMS, t0)
	if !w.admit(ChannelSMS, t0) {
		t.Error("released slot must be usable")
	}
	// Releasing something that was never admitted changes nothing.
	w.release(ChannelSMS, t0.Add(time.Hour))
	if w.admit(ChannelSMS, t0) {
		t.Error("release of an unknown admission must not free a slot")
	}
	if got := w.snapshot()[ChannelSMS][t0.Unix()]; got != 1 {
		t.Errorf("per-second count = %d, want 1 (release must undo the count)", got)
	}
}

func TestWindow_NoCalendarSecondExceedsTheLimit(t *testing.T) {
	const limit = 100
	w := newWindow(limit, time.Second)
	// Hammer one channel at 1000 requests/second of simulated time for 5s.
	admitted := 0
	for i := 0; i < 5000; i++ {
		if w.admit(ChannelSMS, t0.Add(time.Duration(i)*time.Millisecond)) {
			admitted++
		}
	}
	for sec, n := range w.snapshot()[ChannelSMS] {
		if n > limit {
			t.Errorf("second %d admitted %d > %d", sec, n, limit)
		}
	}
	if admitted != 5*limit {
		t.Errorf("admitted %d, want %d (limit per second for 5 seconds)", admitted, 5*limit)
	}
}
