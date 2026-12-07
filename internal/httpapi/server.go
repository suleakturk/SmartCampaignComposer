package httpapi

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"smartcampaigncomposer/internal/campaign"
	"smartcampaigncomposer/internal/config"
	"smartcampaigncomposer/internal/llm"
)

// StreamInterval is how often the stats stream sends a snapshot.
const StreamInterval = time.Second

// Server holds the dependencies of the handlers.
type Server struct {
	svc      *campaign.Service
	logger   *slog.Logger
	llmCfg   config.LLM
	interval time.Duration
}

// Config configures New.
type Config struct {
	Service *campaign.Service
	Logger  *slog.Logger
	LLM     config.LLM // shown by /api/v1/info (never the key)
	// StreamInterval overrides the stats stream period (tests); 0 = default.
	StreamInterval time.Duration
}

// Routes registers the campaign API on mux. Readiness, health and metrics
// are registered by cmd/api.
func Routes(mux *http.ServeMux, cfg Config) {
	s := &Server{svc: cfg.Service, logger: cfg.Logger, llmCfg: cfg.LLM, interval: cfg.StreamInterval}
	if s.logger == nil {
		s.logger = slog.Default()
	}
	if s.interval <= 0 {
		s.interval = StreamInterval
	}
	h := func(f http.HandlerFunc) http.HandlerFunc { return s.recoverer(f) }
	const p = "/api/v1/campaigns"
	mux.HandleFunc("GET /api/v1/info", h(s.info))
	mux.HandleFunc("POST "+p, h(s.create))
	mux.HandleFunc("GET "+p, h(s.list))
	mux.HandleFunc("GET "+p+"/{id}", h(s.get))
	mux.HandleFunc("POST "+p+"/{id}/segment/generate", h(s.generateSegment))
	mux.HandleFunc("PUT "+p+"/{id}/segment", h(s.putSegment))
	mux.HandleFunc("GET "+p+"/{id}/audience", h(s.audience))
	mux.HandleFunc("POST "+p+"/{id}/content/generate", h(s.generateContent))
	mux.HandleFunc("PUT "+p+"/{id}/content", h(s.putContent))
	mux.HandleFunc("GET "+p+"/{id}/content/preview", h(s.preview))
	mux.HandleFunc("POST "+p+"/{id}/approve", h(s.approve))
	mux.HandleFunc("POST "+p+"/{id}/cancel", h(s.cancel))
	mux.HandleFunc("GET "+p+"/{id}/stats", h(s.stats))
	mux.HandleFunc("GET "+p+"/{id}/stream", h(s.stream))
	mux.HandleFunc("GET "+p+"/{id}/deliveries", h(s.deliveries))
	mux.HandleFunc("GET "+p+"/{id}/deliveries/{did}/attempts", h(s.attempts))
}

// recoverer turns a panic in a handler into a 500 instead of a dropped
// connection.
func (s *Server) recoverer(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if err, ok := v.(error); ok && errors.Is(err, http.ErrAbortHandler) {
					panic(v)
				}
				s.logger.Error("handler panic", "path", r.URL.Path, "panic", fmt.Sprint(v))
				writeJSON(w, http.StatusInternalServerError, errorBody{Error: errorPayload{Code: "INTERNAL", Message: "iç sunucu hatası"}})
			}
		}()
		next(w, r)
	}
}

func (s *Server) info(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"llm_provider": string(s.llmCfg.Provider),
		"llm_model":    s.llmCfg.Model,
		"demo":         true,
		"auth":         "none",
	})
}

func (s *Server) create(w http.ResponseWriter, r *http.Request) {
	var in campaign.CreateInput
	if err := decode(w, r, &in); err != nil {
		s.writeError(w, r, err)
		return
	}
	c, err := s.svc.Create(r.Context(), in)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	w.Header().Set("Location", "/api/v1/campaigns/"+c.ID)
	writeJSON(w, http.StatusCreated, c)
}

func (s *Server) list(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	cs, err := s.svc.List(r.Context(), limit)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": cs})
}

func (s *Server) get(w http.ResponseWriter, r *http.Request) {
	c, err := s.svc.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) generateSegment(w http.ResponseWriter, r *http.Request) {
	res, err := s.svc.GenerateSegment(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) putSegment(w http.ResponseWriter, r *http.Request) {
	var in campaign.PutSegmentInput
	if err := decode(w, r, &in); err != nil {
		s.writeError(w, r, err)
		return
	}
	res, err := s.svc.PutSegment(r.Context(), r.PathValue("id"), in)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) audience(w http.ResponseWriter, r *http.Request) {
	v, err := s.svc.Audience(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// generateContent streams the model's tool input as SSE: `delta` (a JSON
// fragment of the attempt), `repair` (the attempt failed, a new one starts),
// then `validation` and `done` with the final result, or `error`.
func (s *Server) generateContent(w http.ResponseWriter, r *http.Request) {
	sse := newSSE(w)
	res, err := s.svc.GenerateContent(r.Context(), r.PathValue("id"), func(d llm.ContentDelta) {
		switch d.Type {
		case llm.DeltaPartial:
			_ = sse.Event("delta", map[string]any{"attempt": d.Attempt, "partial_json": d.PartialJSON})
		case llm.DeltaRepair:
			_ = sse.Event("repair", map[string]any{"attempt": d.Attempt, "issues": d.Issues})
		}
	})
	if err != nil {
		if !sse.Started() {
			s.writeError(w, r, err)
			return
		}
		_, p := classify(s.logger, r, err)
		_ = sse.Event("error", p)
		return
	}
	_ = sse.Event("validation", map[string]any{"valid": !hasErrors(res), "saved": res.Saved, "issues": res.Validation})
	_ = sse.Event("done", res)
}

func hasErrors(res campaign.ContentResult) bool {
	for _, i := range res.Validation {
		if i.Severity == "error" {
			return true
		}
	}
	return false
}

func (s *Server) putContent(w http.ResponseWriter, r *http.Request) {
	var in campaign.PutContentInput
	if err := decode(w, r, &in); err != nil {
		s.writeError(w, r, err)
		return
	}
	res, err := s.svc.PutContent(r.Context(), r.PathValue("id"), in)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) preview(w http.ResponseWriter, r *http.Request) {
	var userID int64
	if v := r.URL.Query().Get("user_id"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 {
			s.writeError(w, r, badRequest("user_id pozitif bir tam sayı olmalı"))
			return
		}
		userID = n
	}
	res, err := s.svc.Preview(r.Context(), r.PathValue("id"), userID)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) approve(w http.ResponseWriter, r *http.Request) {
	var in campaign.ApproveInput
	if err := decode(w, r, &in); err != nil {
		s.writeError(w, r, err)
		return
	}
	res, err := s.svc.Approve(r.Context(), r.PathValue("id"), in)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) cancel(w http.ResponseWriter, r *http.Request) {
	c, err := s.svc.Cancel(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) stats(w http.ResponseWriter, r *http.Request) {
	st, err := s.svc.Stats(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// stream sends a `stats` event right away and then every interval, until the
// campaign has finished (then one `end` event) or the client leaves.
func (s *Server) stream(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sse := newSSE(w)
	tick := time.NewTicker(s.interval)
	defer tick.Stop()
	for {
		st, err := s.svc.Stats(r.Context(), id)
		if err != nil {
			if !sse.Started() {
				s.writeError(w, r, err)
				return
			}
			if r.Context().Err() == nil {
				_, p := classify(s.logger, r, err)
				_ = sse.Event("error", p)
			}
			return
		}
		if err := sse.Event("stats", st); err != nil {
			return
		}
		if st.Finished {
			_ = sse.Event("end", map[string]any{"status": st.Status})
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
		}
	}
}

func (s *Server) deliveries(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	page, err := s.svc.Deliveries(r.Context(), r.PathValue("id"), campaign.DeliveryFilter{
		Status: q.Get("status"), Channel: q.Get("channel"), FinalReason: q.Get("final_reason"),
		Cursor: q.Get("cursor"), Limit: limit,
	})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) attempts(w http.ResponseWriter, r *http.Request) {
	items, err := s.svc.Attempts(r.Context(), r.PathValue("id"), r.PathValue("did"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// Mount registers everything cmd/api serves: the campaign routes, liveness,
// readiness, delivery health and metrics.
func Mount(mux *http.ServeMux, cfg Config, ready http.HandlerFunc, deliveryHealth http.HandlerFunc, metrics http.Handler) {
	Routes(mux, cfg)
	mux.HandleFunc("GET /readyz", ready)
	mux.HandleFunc("GET /api/v1/health/delivery", deliveryHealth)
	mux.Handle("GET /metrics", metrics)
}
