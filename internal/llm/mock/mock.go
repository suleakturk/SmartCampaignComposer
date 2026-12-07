// Package mock is a deterministic llm.Backend for tests and for running the
// system without an API key (LLM_PROVIDER=mock). It answers from fixtures
// built from the brief, or from a Scenario that tests inject. It goes through
// the same Engine as the real backend, so validation and repair are the real
// ones.
package mock

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"smartcampaigncomposer/internal/llm"
	"smartcampaigncomposer/internal/segment"
)

// Scenario decides the model's answer for call number call (1-based, counted
// per Backend). Return the tool input as JSON, or an error to fail the call.
type Scenario func(call int, t llm.Turn) (json.RawMessage, error)

// Backend implements llm.Backend.
type Backend struct {
	scenario Scenario
	delay    time.Duration
	chunk    int

	mu    sync.Mutex
	calls []llm.Turn
}

// Option configures a Backend.
type Option func(*Backend)

// WithScenario replaces the brief-based fixtures.
func WithScenario(s Scenario) Option { return func(b *Backend) { b.scenario = s } }

// WithDelay makes every call wait (or until its context ends) before
// answering; used to exercise timeouts.
func WithDelay(d time.Duration) Option { return func(b *Backend) { b.delay = d } }

// New returns a Backend. Without options it answers from fixtures.
func New(opts ...Option) *Backend {
	b := &Backend{chunk: 12}
	for _, o := range opts {
		o(b)
	}
	return b
}

var _ llm.Backend = (*Backend)(nil)

// Name implements llm.Backend.
func (b *Backend) Name() string { return "mock" }

// Calls returns the turns received so far, oldest first.
func (b *Backend) Calls() []llm.Turn {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]llm.Turn(nil), b.calls...)
}

// Generate implements llm.Backend.
func (b *Backend) Generate(ctx context.Context, t llm.Turn) (llm.Output, error) {
	b.mu.Lock()
	b.calls = append(b.calls, t)
	n := len(b.calls)
	b.mu.Unlock()

	if b.delay > 0 {
		select {
		case <-time.After(b.delay):
		case <-ctx.Done():
			return llm.Output{}, ctx.Err()
		}
	}
	if err := ctx.Err(); err != nil {
		return llm.Output{}, err
	}
	var raw json.RawMessage
	var err error
	if b.scenario != nil {
		raw, err = b.scenario(n, t)
	} else {
		raw, err = fixture(t)
	}
	if err != nil {
		return llm.Output{}, err
	}
	if t.Stream && t.OnDelta != nil {
		s := string(raw)
		for len(s) > 0 {
			k := min(b.chunk, len(s))
			t.OnDelta(s[:k])
			s = s[k:]
		}
	}
	return llm.Output{
		ToolUseID:    fmt.Sprintf("mock_%d", n),
		Input:        raw,
		Model:        "mock",
		InputTokens:  len(t.User) / 4,
		OutputTokens: len(raw) / 4,
	}, nil
}

var (
	urlRE    = regexp.MustCompile(`https?://[^\s,;)]+`)
	couponRE = regexp.MustCompile(`\b[A-Z][A-Z0-9]*[0-9][A-Z0-9]*\b`)
	daysRE   = regexp.MustCompile(`(\d+)\s*gün`)
)

// defaultWithinDays is the event window when the brief names no "N gün".
const defaultWithinDays = 30

// windowDays reads the first "N gün" in the (lower-cased) brief, such as
// "son 5 günde", and clamps it to the range the segment validator accepts.
// It reads a number the brief states; it does not interpret phrases like
// "geçen hafta".
func windowDays(brief string) int {
	m := daysRE.FindStringSubmatch(brief)
	if m == nil {
		return defaultWithinDays
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return segment.MaxWithinDays // too many digits for an int
	}
	return max(segment.MinWithinDays, min(n, segment.MaxWithinDays))
}

// fixture builds a plausible answer from the brief by keyword. It is a test
// double, not a language model.
func fixture(t llm.Turn) (json.RawMessage, error) {
	switch t.Kind {
	case llm.KindSegment:
		return segmentFixture(t)
	case llm.KindContent:
		return contentFixture(t)
	}
	return nil, fmt.Errorf("mock: unknown kind %q", t.Kind)
}

func segmentFixture(t llm.Turn) (json.RawMessage, error) {
	brief := strings.ToLower(t.Brief)
	var conds []map[string]any
	var codes []string
	for _, c := range t.Cities {
		if strings.Contains(brief, strings.ToLower(c.Code)) || strings.Contains(brief, strings.ToLower(c.Name)) {
			codes = append(codes, c.Code)
		}
	}
	if len(codes) > 0 {
		conds = append(conds, map[string]any{"field": "city", "op": "in", "values": codes})
	}
	days := windowDays(brief)
	if strings.Contains(brief, "sepet") {
		conds = append(conds, map[string]any{"field": "cart_add", "op": "performed", "within_days": days})
	}
	if strings.Contains(brief, "satın alma") || strings.Contains(brief, "almamış") || strings.Contains(brief, "almayan") {
		conds = append(conds, map[string]any{"field": "purchase", "op": "not_performed", "within_days": days})
	}
	unsupported := []string{}
	if strings.Contains(brief, "yaş") {
		unsupported = append(unsupported, "Yaş kriteri desteklenmiyor")
	}
	if len(conds) == 0 {
		conds = append(conds, map[string]any{"field": "language", "op": "eq", "values": []string{"tr"}})
	}
	return json.Marshal(map[string]any{
		"segment":              map[string]any{"op": "and", "children": conds},
		"unsupported_criteria": unsupported,
	})
}

func contentFixture(t llm.Turn) (json.RawMessage, error) {
	link := urlRE.FindString(t.Brief)
	out := map[string]any{}
	for _, ch := range t.Channels {
		switch ch {
		case "sms":
			s := "Merhaba {{first_name}}, sepetin seni bekliyor."
			if link != "" {
				s += " " + link
			}
			out["sms_body"] = s
		case "email":
			body := "Merhaba {{first_name}},\n\nSepetindeki ürünler seni bekliyor."
			if code := couponRE.FindString(t.Brief); code != "" {
				body += "\nKupon kodu: " + code
			}
			if link != "" {
				body += "\n\n" + link
			}
			out["email_subject"] = "Sepetin seni bekliyor"
			out["email_body"] = body
		}
	}
	return json.Marshal(out)
}
