package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"smartcampaigncomposer/internal/content"
	"smartcampaigncomposer/internal/segment"
)

// Config tunes Engine.
type Config struct {
	// Timeout bounds each model call (not the whole repair loop).
	Timeout time.Duration
	// MaxRepairAttempts is the number of repair rounds after the first call,
	// so there are at most 1+MaxRepairAttempts model calls (D-04: 2).
	MaxRepairAttempts int
}

// Engine implements Provider on top of a Backend.
type Engine struct {
	b   Backend
	cfg Config
}

// NewEngine returns a Provider that calls b and repairs invalid answers.
func NewEngine(b Backend, cfg Config) *Engine {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 60 * time.Second
	}
	if cfg.MaxRepairAttempts < 0 {
		cfg.MaxRepairAttempts = 0
	}
	return &Engine{b: b, cfg: cfg}
}

var _ Provider = (*Engine)(nil)

// verdict is the result of checking one model answer.
type verdict struct {
	outcome  string          // OutcomeValid, OutcomeInvalid or OutcomeUnparsable
	issues   json.RawMessage // issues as JSON; the repair feedback
	repairOK bool            // false stops the loop (nothing to repair)
}

// loop runs the call/validate/repair cycle. check judges one answer; onRepair
// is told why another attempt starts. It returns the last output received
// (zero Output if the last call failed) and a non-nil error only for a failed
// call, never for an invalid answer.
func (e *Engine) loop(ctx context.Context, t Turn, u *Usage,
	check func(Output) verdict, onRepair func(attempt int, issues json.RawMessage)) (Output, error) {
	u.Provider = e.b.Name()
	var last Output
	for n := 1; ; n++ {
		if err := ctx.Err(); err != nil {
			return last, err
		}
		att := Attempt{Number: n, Repair: n > 1}
		callCtx, cancel := context.WithTimeout(ctx, e.cfg.Timeout)
		start := time.Now()
		out, err := e.b.Generate(callCtx, t)
		att.Latency = time.Since(start)
		timedOut := callCtx.Err() != nil && ctx.Err() == nil
		cancel()

		att.Model, att.InputTokens, att.OutputTokens = out.Model, out.InputTokens, out.OutputTokens
		u.add(att)
		if err != nil {
			switch {
			case ctx.Err() != nil:
				err = ctx.Err()
				att.Outcome = OutcomeError
			case timedOut || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrTimeout):
				err = ErrTimeout
				att.Outcome = OutcomeTimeout
			default:
				att.Outcome = OutcomeError
			}
			att.Err = err.Error()
			u.setLast(att)
			return last, fmt.Errorf("llm: attempt %d: %w", n, err)
		}
		last = out
		att.Raw = out.Input

		v := check(out)
		att.Outcome = v.outcome
		if v.outcome != OutcomeValid {
			att.Issues = v.issues
		}
		u.setLast(att)
		if v.outcome == OutcomeValid || n > e.cfg.MaxRepairAttempts {
			return last, nil
		}
		t.History = append(append([]Exchange(nil), t.History...), Exchange{
			ToolUseID: out.ToolUseID,
			Input:     out.Input,
			Feedback:  feedback(v.issues),
		})
		if onRepair != nil {
			onRepair(n+1, v.issues)
		}
	}
}

// add records an attempt and its tokens; setLast replaces the attempt that
// add recorded once its outcome is known.
func (u *Usage) add(a Attempt) {
	u.Attempts = append(u.Attempts, a)
	u.InputTokens += a.InputTokens
	u.OutputTokens += a.OutputTokens
	if a.Model != "" {
		u.Model = a.Model
	}
}

func (u *Usage) setLast(a Attempt) { u.Attempts[len(u.Attempts)-1] = a }

func feedback(issues json.RawMessage) string {
	return `The tool input was rejected. Fix every issue below and call the tool again with the complete corrected input. Issues (JSON): ` + string(issues)
}

// decodeStrict decodes one JSON value and rejects unknown keys and trailing
// data, so a misspelled key cannot pass silently.
func decodeStrict(raw []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if dec.More() {
		return errors.New("unexpected data after the JSON value")
	}
	return nil
}

// GenerateSegment implements Provider.
func (e *Engine) GenerateSegment(ctx context.Context, req SegmentRequest) (SegmentProposal, Usage, error) {
	cities := make(map[string]struct{}, len(req.Cities))
	for _, c := range req.Cities {
		cities[c.Code] = struct{}{}
	}
	var prop SegmentProposal
	var usage Usage
	check := func(o Output) verdict {
		prop = SegmentProposal{Raw: o.Input}
		p, err := segment.ParseProposal(o.Input)
		if err != nil {
			prop.Issues = []segment.Issue{{Path: "$", Code: CodeInvalidJSON, Message: "geçerli JSON değil: " + err.Error()}}
			return verdict{OutcomeUnparsable, mustJSON(prop.Issues), true}
		}
		prop.Segment, prop.UnsupportedCriteria = p.Segment, p.UnsupportedCriteria
		prop.Issues = segment.ValidateProposal(p, cities)
		if len(prop.Issues) > 0 {
			// prop.Issues point into the segment (what the UI edits); the
			// model needs paths into its own tool input.
			return verdict{OutcomeInvalid, mustJSON(underSegment(prop.Issues)), true}
		}
		return verdict{outcome: OutcomeValid}
	}
	_, err := e.loop(ctx, segmentTurn(req), &usage, check, nil)
	if err != nil {
		return SegmentProposal{}, usage, err
	}
	return prop, usage, nil
}

// underSegment returns copies of issues whose paths start at the tool input
// ("$.segment...") instead of at the segment root ("$...").
func underSegment(in []segment.Issue) []segment.Issue {
	out := make([]segment.Issue, len(in))
	for i, is := range in {
		is.Path = "$.segment" + strings.TrimPrefix(is.Path, "$")
		out[i] = is
	}
	return out
}

// Issue code for model output that is not the expected JSON.
const CodeInvalidJSON = "invalid_json"

// StreamContent implements Provider.
func (e *Engine) StreamContent(ctx context.Context, req ContentRequest, onDelta func(ContentDelta)) (ContentProposal, Usage, error) {
	want := map[content.Channel]bool{}
	for _, c := range req.Channels {
		want[c] = true
	}
	if !want[content.SMS] && !want[content.Email] {
		return ContentProposal{}, Usage{}, errors.New("llm: content request needs at least one channel")
	}
	opts := content.Options{Brief: req.Brief, MaxValueLen: req.MaxValueLen}

	t := contentTurn(req)
	attempt := 1
	t.Stream = true
	t.OnDelta = func(s string) {
		if onDelta != nil {
			onDelta(ContentDelta{Type: DeltaPartial, Attempt: attempt, PartialJSON: s})
		}
	}

	var prop ContentProposal
	var usage Usage
	check := func(o Output) verdict {
		prop = ContentProposal{Raw: o.Input}
		var in struct {
			SMSBody      *string `json:"sms_body"`
			EmailSubject *string `json:"email_subject"`
			EmailBody    *string `json:"email_body"`
		}
		if err := decodeStrict(o.Input, &in); err != nil {
			prop.Issues = []content.Issue{{Field: "$", Code: CodeInvalidJSON, Severity: content.SeverityError, Message: "geçerli JSON değil: " + err.Error()}}
			return verdict{OutcomeUnparsable, mustJSON(prop.Issues), true}
		}
		var issues []content.Issue
		if want[content.SMS] {
			prop.SMSBody = deref(in.SMSBody)
			issues = append(issues, requireField(in.SMSBody, content.FieldSMSBody)...)
			issues = append(issues, content.ValidateSMS(prop.SMSBody, opts)...)
		} else if in.SMSBody != nil {
			issues = append(issues, unrequested(content.FieldSMSBody))
		}
		if want[content.Email] {
			prop.EmailSubject, prop.EmailBody = deref(in.EmailSubject), deref(in.EmailBody)
			issues = append(issues, requireField(in.EmailSubject, content.FieldEmailSubject)...)
			issues = append(issues, requireField(in.EmailBody, content.FieldEmailBody)...)
			issues = append(issues, content.ValidateEmail(prop.EmailSubject, prop.EmailBody, opts)...)
		} else if in.EmailSubject != nil || in.EmailBody != nil {
			issues = append(issues, unrequested(content.FieldEmailSubject))
		}
		prop.Issues = issues
		if content.HasErrors(issues) {
			return verdict{OutcomeInvalid, mustJSON(errorsOnly(issues)), true}
		}
		return verdict{outcome: OutcomeValid}
	}
	onRepair := func(next int, issues json.RawMessage) {
		attempt = next
		if onDelta == nil {
			return
		}
		var is []content.Issue
		_ = json.Unmarshal(issues, &is)
		onDelta(ContentDelta{Type: DeltaRepair, Attempt: next, Issues: is})
	}
	_, err := e.loop(ctx, t, &usage, check, onRepair)
	if err != nil {
		return ContentProposal{}, usage, err
	}
	return prop, usage, nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func requireField(p *string, field string) []content.Issue {
	if p != nil {
		return nil
	}
	return []content.Issue{{Field: field, Code: "field_missing", Severity: content.SeverityError, Message: field + " istenen bir kanal için zorunlu"}}
}

func unrequested(field string) content.Issue {
	return content.Issue{Field: field, Code: "field_not_requested", Severity: content.SeverityError, Message: "bu kanal istenmedi; alanlarını boş bırakın"}
}

func errorsOnly(in []content.Issue) []content.Issue {
	var out []content.Issue
	for _, i := range in {
		if i.Severity == content.SeverityError {
			out = append(out, i)
		}
	}
	return out
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil { // issue types are plain structs; cannot happen
		return json.RawMessage(`[]`)
	}
	return b
}
