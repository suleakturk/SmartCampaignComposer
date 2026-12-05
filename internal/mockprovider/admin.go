package mockprovider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"
)

// registerAdmin mounts /admin/*. Unless the server was started with
// PROVIDER_ADMIN=true every /admin path answers 404, as if it did not exist.
// Admin handlers only read state or reset it between tests; none of them is
// on the send path and none takes a lock the send path waits on for long.
func (s *Server) registerAdmin(mux *http.ServeMux) {
	if !s.admin {
		mux.HandleFunc("/admin/", http.NotFound)
		return
	}
	mux.HandleFunc("GET /admin/messages", s.adminMessages)
	mux.HandleFunc("GET /admin/stats", s.adminStats)
	mux.HandleFunc("POST /admin/chaos/rules", s.adminAddRule)
	mux.HandleFunc("POST /admin/reset", s.adminReset)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

type messageView struct {
	IdempotencyKey  string    `json:"idempotency_key"`
	Channel         Channel   `json:"channel"`
	To              string    `json:"to"`
	ProviderMessage string    `json:"provider_message_id"`
	PayloadHash     string    `json:"payload_hash"`
	AcceptedAt      time.Time `json:"accepted_at"`
}

// adminMessages lists accepted messages: ?channel=sms|email, ?limit=n (default 1000).
func (s *Server) adminMessages(w http.ResponseWriter, r *http.Request) {
	ch := Channel(r.URL.Query().Get("channel"))
	if ch != "" && ch != ChannelSMS && ch != ChannelEmail {
		writeError(w, http.StatusBadRequest, CodeInvalidRequest, "channel must be sms or email")
		return
	}
	limit := 1000
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 100000 {
			writeError(w, http.StatusBadRequest, CodeInvalidRequest, "limit must be between 1 and 100000")
			return
		}
		limit = n
	}
	recs, err := s.store.accepted(r.Context(), ch, limit)
	if err != nil {
		s.internalError(w, err)
		return
	}
	out := make([]messageView, 0, len(recs))
	for _, rec := range recs {
		out = append(out, messageView{rec.Key, rec.Channel, rec.Recipient, *rec.MessageID, rec.Hash, rec.CreatedAt})
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": out})
}

// adminStats reports counters. "records" come from the database and survive
// a restart; everything else is in memory.
func (s *Server) adminStats(w http.ResponseWriter, r *http.Request) {
	accepted, rejected, err := s.store.counts(r.Context())
	if err != nil {
		s.internalError(w, err)
		return
	}
	perSec := s.window.snapshot()
	peak := map[Channel]int{}
	for ch, m := range perSec {
		for _, n := range m {
			peak[ch] = max(peak[ch], n)
		}
	}
	s.mu.Lock()
	totals := s.stats
	keys := make(map[string]keyCount, len(s.keys))
	for k, v := range s.keys {
		keys[k] = *v
	}
	s.mu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"records": map[string]int{"accepted": accepted, "rejected": rejected},
		"totals":  totals,
		"window": map[string]any{
			"limit":                  s.limit,
			"span_seconds":           int(windowSpan.Seconds()),
			"admitted_per_second":    perSec,
			"max_admitted_in_second": peak,
		},
		"keys": keys,
	})
}

type ruleRequest struct {
	Match  ruleMatch `json:"match"`
	Action action    `json:"action"`
	Delay  string    `json:"delay"`
	Status int       `json:"status"`
}

func (s *Server) adminAddRule(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var req ruleRequest
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, CodeInvalidRequest, "invalid JSON: "+err.Error())
		return
	}
	var delay time.Duration
	if req.Delay != "" {
		d, err := time.ParseDuration(req.Delay)
		if err != nil {
			writeError(w, http.StatusBadRequest, CodeInvalidRequest, fmt.Sprintf("delay must be a Go duration such as 1s: %v", err))
			return
		}
		delay = d
	}
	created, err := s.chaos.addRule(rule{Match: req.Match, Action: req.Action, Delay: delay, Status: req.Status})
	if err != nil {
		writeError(w, http.StatusBadRequest, CodeInvalidRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

// adminReset empties the idempotency table, the counters, the window and the
// chaos rules, for test isolation.
func (s *Server) adminReset(w http.ResponseWriter, r *http.Request) {
	if err := s.store.reset(r.Context()); err != nil {
		s.internalError(w, err)
		return
	}
	s.resetMemory()
	writeJSON(w, http.StatusOK, map[string]string{"status": "reset"})
}
