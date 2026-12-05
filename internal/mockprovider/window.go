package mockprovider

import (
	"sync"
	"time"
)

// window is a sliding-window request limiter with one independent window per
// channel. It keeps a log of admission times: a request is admitted when
// fewer than limit admissions happened in the last span (half-open: an
// admission at t stops counting at exactly t+span). Because every window of
// length span holds at most limit admissions, every calendar second holds at
// most limit too, which is what the per-second statistics rely on.
type window struct {
	mu     sync.Mutex
	limit  int
	span   time.Duration
	hits   map[Channel][]time.Time
	perSec map[Channel]map[int64]int
}

func newWindow(limit int, span time.Duration) *window {
	return &window{
		limit:  limit,
		span:   span,
		hits:   map[Channel][]time.Time{},
		perSec: map[Channel]map[int64]int{},
	}
}

// admit records an admission at now and reports whether the request may
// proceed. Denied requests are not recorded, so a client that keeps retrying
// cannot starve itself.
func (w *window) admit(ch Channel, now time.Time) bool {
	w.mu.Lock()
	defer w.mu.Unlock()

	log := w.hits[ch]
	drop := 0
	for drop < len(log) && now.Sub(log[drop]) >= w.span {
		drop++
	}
	log = log[drop:]
	if len(log) >= w.limit {
		w.hits[ch] = log
		return false
	}
	w.hits[ch] = append(log, now)
	if w.perSec[ch] == nil {
		w.perSec[ch] = map[int64]int{}
	}
	w.perSec[ch][now.Unix()]++
	return true
}

// release gives back an admission made at now. It is used when a request that
// passed the window turns out to be a replay: a replay is not a new send and
// must not use up capacity.
func (w *window) release(ch Channel, now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()

	log := w.hits[ch]
	for i := len(log) - 1; i >= 0; i-- {
		if log[i].Equal(now) {
			w.hits[ch] = append(log[:i:i], log[i+1:]...)
			if w.perSec[ch][now.Unix()] > 0 {
				w.perSec[ch][now.Unix()]--
			}
			return
		}
	}
}

// snapshot returns the admissions per calendar second, per channel.
func (w *window) snapshot() map[Channel]map[int64]int {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make(map[Channel]map[int64]int, len(w.perSec))
	for ch, m := range w.perSec {
		cp := make(map[int64]int, len(m))
		for s, n := range m {
			if n > 0 {
				cp[s] = n
			}
		}
		out[ch] = cp
	}
	return out
}

func (w *window) reset() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.hits = map[Channel][]time.Time{}
	w.perSec = map[Channel]map[int64]int{}
}
