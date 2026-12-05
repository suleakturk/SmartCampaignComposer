// Package mockprovider implements the mock SMS/e-mail provider: idempotent
// send endpoints backed by PostgreSQL, a per-channel sliding-window rate
// limit, deterministic chaos, and admin endpoints for tests.
//
// Request handling order (docs/ARCHITECTURE.md §7.8):
//
//  1. Missing Idempotency-Key or malformed body: 400, nothing recorded.
//  2. An existing record for the key: replay it (or 422 for a different
//     payload). Replays skip the rate limit and chaos: they are not new sends.
//  3. Sliding-window limit: 429, nothing recorded.
//  4. Chaos before acceptance (delay, 5xx, 429): nothing recorded.
//     Requests that share a key are serialised inside the process, so a
//     duplicate waits for the original and is replayed instead of using up
//     window capacity. Across processes the database decides (step 5).
//  5. One transaction inserts the acceptance (or the permanent rejection) and
//     its idempotency record. Losing a race on the key turns into a replay.
//  6. Chaos after acceptance (drop_after_accept): the connection is cut after
//     the commit, so the caller never sees the answer that was recorded.
package mockprovider

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"smartcampaigncomposer/internal/config"
)

const (
	windowSpan   = time.Second
	maxKeyLength = 255
)

// Options configures a Server.
type Options struct {
	Pool   *pgxpool.Pool
	Config config.MockProvider
	Logger *slog.Logger
	// Now is the clock; nil means time.Now. Tests inject a fake one.
	Now func() time.Time
}

// Server is the mock provider.
type Server struct {
	store   *recordStore
	window  *window
	chaos   *chaos
	logger  *slog.Logger
	now     func() time.Time
	admin   bool
	limit   int
	retryAf int // Retry-After header value, whole seconds

	locks keyLocker

	mu    sync.Mutex
	stats stats
	keys  map[string]*keyCount
}

// keyLocker serialises requests that share an idempotency key inside this
// process. A duplicate then waits for the first request to finish and is
// answered from its record, without ever touching the rate-limit window. The
// database still decides across processes (see the insert conflict path).
type keyLocker struct {
	mu sync.Mutex
	m  map[string]*keyLock
}

type keyLock struct {
	mu   sync.Mutex
	refs int
}

func (k *keyLocker) lock(key string) (unlock func()) {
	k.mu.Lock()
	if k.m == nil {
		k.m = map[string]*keyLock{}
	}
	l := k.m[key]
	if l == nil {
		l = &keyLock{}
		k.m[key] = l
	}
	l.refs++
	k.mu.Unlock()

	l.mu.Lock()
	return func() {
		l.mu.Unlock()
		k.mu.Lock()
		l.refs--
		if l.refs == 0 {
			delete(k.m, key)
		}
		k.mu.Unlock()
	}
}

// stats are in-memory counters, reset by POST /admin/reset and lost on restart.
type stats struct {
	Requests         int `json:"requests"`
	Accepted         int `json:"accepted"`
	RejectedPayload  int `json:"rejected_permanent"`
	Replays          int `json:"replays"`
	KeyConflicts     int `json:"key_reuse_conflicts"`
	WindowThrottled  int `json:"window_throttled"`
	Chaos5xx         int `json:"chaos_5xx"`
	Chaos429         int `json:"chaos_429"`
	ChaosPermanent   int `json:"chaos_permanent"`
	DropAfterAccept  int `json:"drop_after_accept"`
	MalformedRequest int `json:"malformed_requests"`
}

type keyCount struct {
	Requests int `json:"requests"`
	Accepted int `json:"accepted"`
}

// New builds a Server.
func New(o Options) *Server {
	cfg := o.Config
	now := o.Now
	if now == nil {
		now = time.Now
	}
	logger := o.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Server{
		store:  &recordStore{pool: o.Pool},
		window: newWindow(cfg.RateLimit, windowSpan),
		chaos: newChaos(chaosRates{
			Seed: cfg.ChaosSeed, Err5xx: cfg.Chaos5xxRate, Throttle429: cfg.Chaos429Rate,
			Permanent: cfg.ChaosPermanentRate, DropAccepted: cfg.ChaosDropAfterAcceptRate,
			LatencyMin: cfg.LatencyMin, LatencyMax: cfg.LatencyMax,
		}),
		logger:  logger,
		now:     now,
		admin:   cfg.Admin,
		limit:   cfg.RateLimit,
		retryAf: int(math.Ceil(cfg.RetryAfter.Seconds())),
		keys:    map[string]*keyCount{},
	}
}

// Register adds the send and admin routes to mux.
func (s *Server) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /sms/send", s.send(ChannelSMS))
	mux.HandleFunc("POST /email/send", s.send(ChannelEmail))
	s.registerAdmin(mux)
}

func (s *Server) send(ch Channel) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()

		key := r.Header.Get("Idempotency-Key")
		if key == "" || len(key) > maxKeyLength {
			s.count(func(st *stats) { st.MalformedRequest++ })
			writeError(w, http.StatusBadRequest, CodeMissingKey,
				fmt.Sprintf("Idempotency-Key header is required (1 to %d characters)", maxKeyLength))
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
		p, err := parseRequest(ch, r.Body)
		if err != nil {
			s.count(func(st *stats) { st.MalformedRequest++ })
			writeError(w, http.StatusBadRequest, CodeInvalidRequest, err.Error())
			return
		}

		unlock := s.locks.lock(key)
		defer unlock()
		n := s.countRequest(key)

		existing, err := s.store.lookup(ctx, key)
		if err != nil {
			s.internalError(w, err)
			return
		}
		if existing != nil {
			s.replay(w, existing, p.Hash)
			return
		}

		// A new send: it must fit the window. admitted is the admission time,
		// kept so that losing the insert race can give the slot back.
		admitted := s.now()
		if !s.window.admit(ch, admitted) {
			s.count(func(st *stats) { st.WindowThrottled++ })
			s.writeThrottled(w, fmt.Sprintf("rate limit of %d requests per second exceeded for %s", s.limit, ch))
			return
		}

		d := s.chaos.decide(ch, key, n)
		if !sleep(ctx, d.PreDelay) {
			return
		}
		switch d.Action {
		case actionError5xx:
			s.count(func(st *stats) { st.Chaos5xx++ })
			writeError(w, d.Status, CodeUnavailable, "injected failure; the request was not processed")
			return
		case actionThrottle429:
			s.count(func(st *stats) { st.Chaos429++ })
			s.writeThrottled(w, "injected throttling; the request was not processed")
			return
		}

		rec := s.decideRecord(key, p, d)
		stored, inserted, err := s.store.insert(ctx, rec)
		if err != nil {
			s.internalError(w, err)
			return
		}
		if !inserted {
			// Another process won the key (within this process the key lock
			// prevents it). Its record answers this request, which was not a
			// new send after all.
			s.window.release(ch, admitted)
			s.replay(w, stored, p.Hash)
			return
		}

		s.count(func(st *stats) {
			if stored.Outcome == outcomeAccepted {
				st.Accepted++
			} else {
				st.RejectedPayload++
				if d.Action == actionRejectPermanent {
					st.ChaosPermanent++
				}
			}
		})
		if stored.Outcome == outcomeAccepted {
			s.countAccepted(key)
		}

		if d.Action == actionDropAfterAccept && stored.Outcome == outcomeAccepted {
			s.count(func(st *stats) { st.DropAfterAccept++ })
			// The commit above happened. Wait, then cut the connection
			// without writing a response.
			sleep(ctx, d.PostDelay)
			panic(http.ErrAbortHandler)
		}
		writeStored(w, stored, false)
	}
}

// decideRecord builds the record of a new request: an acceptance, or a
// permanent rejection when the payload is unacceptable or chaos says so.
func (s *Server) decideRecord(key string, p *parsed, d decision) record {
	rec := record{Key: key, Channel: p.Channel, Recipient: p.To, Hash: p.Hash, CreatedAt: s.now()}
	rej := p.Rejection
	if rej == nil && d.Action == actionRejectPermanent {
		rej = &rejection{CodeRejected, "the provider permanently rejected this message"}
	}
	if rej != nil {
		rec.Outcome, rec.Status = outcomeRejected, http.StatusBadRequest
		rec.Body = errorBody(rej.Code, rej.Message)
		return rec
	}
	id := newMessageID()
	body, _ := json.Marshal(map[string]string{
		"status": "accepted", "channel": string(p.Channel), "provider_message_id": id,
	})
	rec.Outcome, rec.Status, rec.Body, rec.MessageID = outcomeAccepted, http.StatusOK, string(body), &id
	return rec
}

// replay answers from an existing record, or with 422 when the key was used
// for a different payload. Neither writes anything.
func (s *Server) replay(w http.ResponseWriter, rec *record, hash string) {
	if rec.Hash != hash {
		s.count(func(st *stats) { st.KeyConflicts++ })
		writeError(w, http.StatusUnprocessableEntity, CodeKeyReused,
			"this Idempotency-Key was already used with a different payload")
		return
	}
	s.count(func(st *stats) { st.Replays++ })
	writeStored(w, rec, true)
}

func (s *Server) writeThrottled(w http.ResponseWriter, message string) {
	w.Header().Set("Retry-After", fmt.Sprint(s.retryAf))
	writeError(w, http.StatusTooManyRequests, CodeRateLimited, message)
}

func (s *Server) internalError(w http.ResponseWriter, err error) {
	s.logger.Error("mock provider request failed", "err", err)
	writeError(w, http.StatusInternalServerError, CodeInternal, "internal error; the request was not processed")
}

func (s *Server) count(f func(*stats)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f(&s.stats)
}

// countRequest returns the 1-based number of this request for key.
func (s *Server) countRequest(key string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := s.keys[key]
	if k == nil {
		k = &keyCount{}
		s.keys[key] = k
	}
	k.Requests++
	s.stats.Requests++
	return k.Requests
}

func (s *Server) countAccepted(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keys[key].Accepted++
}

func (s *Server) resetMemory() {
	s.mu.Lock()
	s.stats = stats{}
	s.keys = map[string]*keyCount{}
	s.mu.Unlock()
	s.window.reset()
	s.chaos.reset()
}

// sleep waits for d or until ctx ends; it reports whether the full time passed.
func sleep(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

func newMessageID() string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		panic(fmt.Sprintf("read random bytes: %v", err)) // crypto/rand does not fail on supported platforms
	}
	return "pm_" + hex.EncodeToString(b)
}

func errorBody(code, message string) string {
	b, _ := json.Marshal(map[string]any{"error": map[string]string{"code": code, "message": message}})
	return string(b)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(errorBody(code, message)))
}

func writeStored(w http.ResponseWriter, rec *record, replayed bool) {
	w.Header().Set("Content-Type", "application/json")
	if replayed {
		w.Header().Set("Idempotent-Replay", "true")
	}
	w.WriteHeader(rec.Status)
	_, _ = w.Write([]byte(rec.Body))
}
