package campaign

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"smartcampaigncomposer/internal/audience"
	"smartcampaigncomposer/internal/content"
	"smartcampaigncomposer/internal/llm"
	"smartcampaigncomposer/internal/segment"
)

// Observer receives service-level signals for metrics. May be nil.
type Observer interface {
	// LLMCall reports one recorded model call (kind: segment|content).
	LLMCall(kind, outcome string)
}

// Config configures a Service.
type Config struct {
	Pool *pgxpool.Pool
	LLM  llm.Provider
	// DeliveryDeadline is added to the approval time to form deadline_at.
	DeliveryDeadline time.Duration
	Logger           *slog.Logger
	Observer         Observer
}

// Service implements the campaign use cases.
type Service struct {
	pool     *pgxpool.Pool
	llm      llm.Provider
	deadline time.Duration
	logger   *slog.Logger
	obs      Observer
}

// New returns a Service.
func New(cfg Config) *Service {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return &Service{pool: cfg.Pool, llm: cfg.LLM, deadline: cfg.DeliveryDeadline, logger: cfg.Logger, obs: cfg.Observer}
}

// ── create, read ─────────────────────────────────────────────────────────────

// CreateInput is the body of POST /campaigns.
type CreateInput struct {
	Name     string   `json:"name"`
	Brief    string   `json:"brief"`
	Channels []string `json:"channels"`
}

// Create inserts a draft campaign.
func (s *Service) Create(ctx context.Context, in CreateInput) (Campaign, error) {
	name, brief := strings.TrimSpace(in.Name), strings.TrimSpace(in.Brief)
	var problems []string
	if name == "" || utf8.RuneCountInString(name) > MaxNameLen {
		problems = append(problems, fmt.Sprintf("ad zorunlu ve en fazla %d karakter olabilir", MaxNameLen))
	}
	if brief == "" || utf8.RuneCountInString(brief) > MaxBriefLen {
		problems = append(problems, fmt.Sprintf("brif zorunlu ve en fazla %d karakter olabilir", MaxBriefLen))
	}
	channels := dedupChannels(in.Channels)
	if len(channels) == 0 {
		problems = append(problems, `kanallar "sms" ve/veya "email" içeren boş olmayan bir liste olmalı`)
	}
	if len(problems) > 0 {
		return Campaign{}, errf(CodeBadRequest, problems, "%s", strings.Join(problems, "; "))
	}
	c, err := scanCampaign(s.pool.QueryRow(ctx, `
		INSERT INTO campaigns (id, name, brief, status, channels, created_at, updated_at)
		VALUES (gen_random_uuid(), $1, $2, 'draft', $3, now(), now())
		RETURNING `+campaignColumns, name, brief, channels))
	if err != nil {
		return Campaign{}, fmt.Errorf("create campaign: %w", err)
	}
	return c, nil
}

// dedupChannels returns the channels of in, sorted and without duplicates;
// a list with an unknown channel yields nil.
func dedupChannels(in []string) []string {
	for _, ch := range in {
		if ch != "sms" && ch != "email" {
			return nil
		}
	}
	out := slices.Clone(in)
	slices.Sort(out)
	return slices.Compact(out)
}

// Get returns one campaign.
func (s *Service) Get(ctx context.Context, id string) (Campaign, error) {
	return load(ctx, s.pool, id, false)
}

// List returns campaigns, newest first.
func (s *Service) List(ctx context.Context, limit int) ([]Campaign, error) {
	if limit < 1 || limit > 200 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, `SELECT `+campaignColumns+` FROM campaigns ORDER BY created_at DESC, id LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("list campaigns: %w", err)
	}
	defer rows.Close()
	out := []Campaign{}
	for rows.Next() {
		c, err := scanCampaign(rows)
		if err != nil {
			return nil, fmt.Errorf("list campaigns: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ── shared helpers ───────────────────────────────────────────────────────────

func (s *Service) cities(ctx context.Context, q Querier) ([]llm.City, error) {
	rows, err := q.Query(ctx, `SELECT code, name FROM cities ORDER BY code`)
	if err != nil {
		return nil, fmt.Errorf("load cities: %w", err)
	}
	defer rows.Close()
	var out []llm.City
	for rows.Next() {
		var c llm.City
		if err := rows.Scan(&c.Code, &c.Name); err != nil {
			return nil, fmt.Errorf("load cities: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func citySet(cs []llm.City) map[string]struct{} {
	m := make(map[string]struct{}, len(cs))
	for _, c := range cs {
		m[c.Code] = struct{}{}
	}
	return m
}

func cityNames(cs []llm.City) map[string]string {
	m := make(map[string]string, len(cs))
	for _, c := range cs {
		m[c.Code] = c.Name
	}
	return m
}

func dbNow(ctx context.Context, q Querier) (time.Time, error) {
	var t time.Time
	if err := q.QueryRow(ctx, `SELECT now()`).Scan(&t); err != nil {
		return time.Time{}, fmt.Errorf("read database time: %w", err)
	}
	return t, nil
}

func parseSegment(raw json.RawMessage) (segment.Node, error) {
	if len(raw) == 0 {
		return segment.Node{}, errf(CodeInvalidState, nil, "kampanyanın henüz kitlesi yok")
	}
	n, err := segment.Parse(raw)
	if err != nil {
		return segment.Node{}, fmt.Errorf("stored segment is unreadable: %w", err)
	}
	return n, nil
}

func requireEditable(c Campaign) error {
	if !c.editable() {
		return errf(CodeInvalidState, nil, "kampanya durumu %q; tanımı artık değiştirilemez", c.Status)
	}
	return nil
}

// llmError maps a Provider failure to a service error.
func llmError(err error) error {
	switch {
	case errors.Is(err, context.Canceled):
		return err
	case errors.Is(err, llm.ErrTimeout):
		return errf(CodeLLMTimeout, nil, "dil modeli zamanında yanıt vermedi")
	default:
		return errf(CodeLLMFailed, nil, "dil modeli çağrısı başarısız oldu")
	}
}

// recordCalls writes one llm_calls row per attempt (D-20). It runs on a
// context that survives a cancelled request: the calls were made and paid for.
func (s *Service) recordCalls(ctx context.Context, campaignID string, kind llm.Kind, u llm.Usage) {
	if len(u.Attempts) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	batch := &pgx.Batch{}
	for _, a := range u.Attempts {
		outcome := llmOutcome(a.Outcome)
		batch.Queue(`
			INSERT INTO llm_calls (id, campaign_id, kind, provider, model, attempt, outcome,
			                       validation_errors, raw_output, input_tokens, output_tokens, latency_ms, created_at)
			VALUES (gen_random_uuid(), $1, $2, $3, NULLIF($4, ''), $5, $6, $7, $8, $9, $10, $11, now())`,
			campaignID, string(kind), u.Provider, a.Model, a.Number, outcome,
			jsonOrNil(a.Issues), rawAsJSON(a.Raw), a.InputTokens, a.OutputTokens, int(a.Latency.Milliseconds()))
		if s.obs != nil {
			s.obs.LLMCall(string(kind), outcome)
		}
	}
	res := s.pool.SendBatch(ctx, batch)
	defer func() { _ = res.Close() }()
	for range u.Attempts {
		if _, err := res.Exec(); err != nil {
			s.logger.Error("could not record llm call", "campaign_id", campaignID, "kind", kind, "err", err)
			return
		}
	}
}

// llmOutcome maps an attempt outcome to the llm_calls CHECK values.
func llmOutcome(o string) string {
	switch o {
	case llm.OutcomeValid:
		return "valid"
	case llm.OutcomeInvalid, llm.OutcomeUnparsable:
		return "invalid"
	default:
		return "error"
	}
}

func jsonOrNil(raw json.RawMessage) any {
	if len(raw) == 0 || !json.Valid(raw) {
		return nil
	}
	return []byte(raw)
}

// rawAsJSON stores model output as jsonb: valid JSON as is, anything else as
// a JSON string, so a broken answer is kept for diagnosis instead of failing
// the insert.
func rawAsJSON(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	if json.Valid(raw) {
		return []byte(raw)
	}
	b, _ := json.Marshal(string(raw))
	return b
}

// ── segment ──────────────────────────────────────────────────────────────────

// SegmentResult is the response of segment generation and editing.
type SegmentResult struct {
	Segment             json.RawMessage `json:"segment"`
	Explanation         string          `json:"explanation"`
	UnsupportedCriteria []string        `json:"unsupported_criteria"`
	Validation          []segment.Issue `json:"validation"`
	Audience            *AudienceView   `json:"audience"`
	SegmentVersion      int             `json:"segment_version"`
	Status              string          `json:"status"`
	// Saved is false when the proposal was invalid and nothing was stored.
	Saved bool `json:"saved"`
}

// GenerateSegment asks the model for a segment (D-04, D-20). A valid
// proposal replaces the campaign's segment (version+1, status segment_ready);
// an invalid one is returned with its issues and stored nowhere, so the user
// can correct it by hand with PutSegment.
func (s *Service) GenerateSegment(ctx context.Context, id string) (SegmentResult, error) {
	c, err := load(ctx, s.pool, id, false)
	if err != nil {
		return SegmentResult{}, err
	}
	if err := requireEditable(c); err != nil {
		return SegmentResult{}, err
	}
	cities, err := s.cities(ctx, s.pool)
	if err != nil {
		return SegmentResult{}, err
	}
	prop, usage, err := s.llm.GenerateSegment(ctx, llm.SegmentRequest{Brief: c.Brief, Cities: cities})
	s.recordCalls(ctx, c.ID, llm.KindSegment, usage)
	if err != nil {
		return SegmentResult{}, llmError(err)
	}

	res := SegmentResult{
		UnsupportedCriteria: orEmpty(prop.UnsupportedCriteria),
		Validation:          orEmptyIssues(prop.Issues),
		SegmentVersion:      c.SegmentVersion,
		Status:              c.Status,
	}
	if !prop.Valid() {
		res.Segment = segmentFromRaw(prop.Raw)
		return res, nil
	}

	expl := segment.Explain(prop.Segment, cityNames(cities))
	saved, err := s.saveSegment(ctx, c.ID, c.SegmentVersion, prop.Segment, expl)
	if err != nil {
		return SegmentResult{}, err
	}
	res.Segment, res.Explanation = saved.Segment, expl
	res.SegmentVersion, res.Status, res.Saved = saved.SegmentVersion, saved.Status, true
	res.Audience, err = s.audienceView(ctx, s.pool, saved)
	if err != nil {
		return SegmentResult{}, err
	}
	return res, nil
}

// segmentFromRaw extracts the "segment" member of a rejected model answer
// for display; anything unreadable yields nil.
func segmentFromRaw(raw json.RawMessage) json.RawMessage {
	var m struct {
		Segment json.RawMessage `json:"segment"`
	}
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	return m.Segment
}

func orEmpty(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

func orEmptyIssues(in []segment.Issue) []segment.Issue {
	if in == nil {
		return []segment.Issue{}
	}
	return in
}

// saveSegment stores a validated segment if the campaign is still at
// baseVersion and editable.
func (s *Service) saveSegment(ctx context.Context, id string, baseVersion int, node segment.Node, explanation string) (Campaign, error) {
	raw, err := json.Marshal(node)
	if err != nil {
		return Campaign{}, fmt.Errorf("encode segment: %w", err)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Campaign{}, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	c, err := load(ctx, tx, id, true)
	if err != nil {
		return Campaign{}, err
	}
	if err := requireEditable(c); err != nil {
		return Campaign{}, err
	}
	if c.SegmentVersion != baseVersion {
		return Campaign{}, errf(CodeVersionMismatch, map[string]int{"current_segment_version": c.SegmentVersion},
			"segment_version %d, %d değil", c.SegmentVersion, baseVersion)
	}
	c, err = scanCampaign(tx.QueryRow(ctx, `
		UPDATE campaigns SET segment = $2, segment_explanation = $3, segment_version = segment_version + 1,
		       status = 'segment_ready', updated_at = now()
		WHERE id = $1 RETURNING `+campaignColumns, id, raw, explanation))
	if err != nil {
		return Campaign{}, fmt.Errorf("save segment: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return Campaign{}, fmt.Errorf("commit: %w", err)
	}
	return c, nil
}

// PutSegmentInput is the body of PUT /campaigns/{id}/segment.
type PutSegmentInput struct {
	Segment            json.RawMessage `json:"segment"`
	BaseSegmentVersion int             `json:"base_segment_version"`
}

// PutSegment stores a hand-edited segment after strict validation.
func (s *Service) PutSegment(ctx context.Context, id string, in PutSegmentInput) (SegmentResult, error) {
	c, err := load(ctx, s.pool, id, false)
	if err != nil {
		return SegmentResult{}, err
	}
	if err := requireEditable(c); err != nil {
		return SegmentResult{}, err
	}
	node, err := segment.Parse(in.Segment)
	if err != nil {
		return SegmentResult{}, errf(CodeValidationFailed,
			[]segment.Issue{{Path: "$", Code: llm.CodeInvalidJSON, Message: "geçerli JSON değil: " + err.Error()}}, "segment geçerli JSON değil: %v", err)
	}
	cities, err := s.cities(ctx, s.pool)
	if err != nil {
		return SegmentResult{}, err
	}
	if issues := segment.Validate(node, citySet(cities)); len(issues) > 0 {
		return SegmentResult{}, errf(CodeValidationFailed, issues, "segmentte %d sorun var", len(issues))
	}
	expl := segment.Explain(node, cityNames(cities))
	saved, err := s.saveSegment(ctx, id, in.BaseSegmentVersion, node, expl)
	if err != nil {
		return SegmentResult{}, err
	}
	view, err := s.audienceView(ctx, s.pool, saved)
	if err != nil {
		return SegmentResult{}, err
	}
	return SegmentResult{
		Segment: saved.Segment, Explanation: expl, UnsupportedCriteria: []string{}, Validation: []segment.Issue{},
		Audience: view, SegmentVersion: saved.SegmentVersion, Status: saved.Status, Saved: true,
	}, nil
}

// ── audience ─────────────────────────────────────────────────────────────────

// ChannelAudience is the bucket count of one channel (ARCHITECTURE §10).
type ChannelAudience struct {
	Eligible       int `json:"eligible"`
	NoConsent      int `json:"no_consent"`
	MissingAddress int `json:"missing_address"`
	InvalidAddress int `json:"invalid_address"`
}

// AudienceView is the response of GET /campaigns/{id}/audience.
type AudienceView struct {
	Matched      int                        `json:"matched"`
	Channels     map[string]ChannelAudience `json:"channels"`
	ReachableAny int                        `json:"reachable_any_channel"`
	Samples      []map[string]any           `json:"samples"`
}

// Audience previews the campaign's segment now.
func (s *Service) Audience(ctx context.Context, id string) (*AudienceView, error) {
	c, err := load(ctx, s.pool, id, false)
	if err != nil {
		return nil, err
	}
	return s.audienceView(ctx, s.pool, c)
}

func (s *Service) audienceView(ctx context.Context, q Querier, c Campaign) (*AudienceView, error) {
	node, err := parseSegment(c.Segment)
	if err != nil {
		return nil, err
	}
	now, err := dbNow(ctx, q)
	if err != nil {
		return nil, err
	}
	b, err := audience.Preview(ctx, q, node, c.contentChannels(), now)
	if err != nil {
		return nil, fmt.Errorf("audience preview: %w", err)
	}
	v := &AudienceView{Matched: b.Matched, ReachableAny: b.ReachableAny, Channels: map[string]ChannelAudience{}}
	for ch, n := range b.Channels {
		v.Channels[string(ch)] = ChannelAudience(n)
	}
	v.Samples, err = s.samples(ctx, q, c, node, now)
	if err != nil {
		return nil, err
	}
	return v, nil
}

// samples returns up to five matched users with their bucket on each channel.
// The bucket is computed with audience.Classify, the Go statement of the rule
// that the SQL behind the counts is tested against.
func (s *Service) samples(ctx context.Context, q Querier, c Campaign, node segment.Node, now time.Time) ([]map[string]any, error) {
	frag, err := segment.Compile(node, segment.CompileOptions{Now: now})
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `
		SELECT u.id, u.first_name, ci.name, u.phone, u.email,
		       EXISTS (SELECT 1 FROM user_consents k WHERE k.user_id = u.id AND k.channel = 'sms'   AND k.status = 'granted'),
		       EXISTS (SELECT 1 FROM user_consents k WHERE k.user_id = u.id AND k.channel = 'email' AND k.status = 'granted')
		FROM users u JOIN cities ci ON ci.code = u.city_code
		WHERE `+frag.SQL+` ORDER BY u.id LIMIT 5`, frag.Args...)
	if err != nil {
		return nil, fmt.Errorf("audience samples: %w", err)
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id int64
		var first, city string
		var phone, email *string
		var smsOK, emailOK bool
		if err := rows.Scan(&id, &first, &city, &phone, &email, &smsOK, &emailOK); err != nil {
			return nil, fmt.Errorf("audience samples: %w", err)
		}
		m := map[string]any{"user_id": id, "first_name": first, "city": city}
		if c.hasChannel(content.SMS) {
			m["sms"] = string(audience.Classify(content.SMS, smsOK, deref(phone)))
		}
		if c.hasChannel(content.Email) {
			m["email"] = string(audience.Classify(content.Email, emailOK, deref(email)))
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
