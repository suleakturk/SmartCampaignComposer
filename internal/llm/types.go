// Package llm turns a campaign brief into a segment proposal and message
// content. A Backend makes one model call; Engine validates the answer with
// the domain validators (segment, content) and runs the repair loop (D-04).
// Nothing here executes model output: a segment is only data until
// segment.Compile turns it into parameterised SQL.
package llm

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"smartcampaigncomposer/internal/content"
	"smartcampaigncomposer/internal/segment"
)

// Provider is what the campaign service depends on (ARCHITECTURE §8).
type Provider interface {
	// GenerateSegment is synchronous. It returns the best proposal found,
	// with the remaining validation issues; an invalid proposal is not an
	// error (the user edits it by hand). Usage is returned even on error.
	GenerateSegment(ctx context.Context, req SegmentRequest) (SegmentProposal, Usage, error)
	// StreamContent streams the model output through onDelta (may be nil)
	// and validates it after the stream ends. Same error rules as above.
	StreamContent(ctx context.Context, req ContentRequest, onDelta func(ContentDelta)) (ContentProposal, Usage, error)
}

// Errors returned by Backend implementations and Engine. Test with errors.Is.
var (
	// ErrTimeout: one model call exceeded the configured timeout.
	ErrTimeout = errors.New("llm: model call timed out")
	// ErrNoToolCall: the model answered without calling the required tool.
	ErrNoToolCall = errors.New("llm: model did not call the required tool")
	// ErrTruncated: the output hit the token limit, so the tool input is cut.
	ErrTruncated = errors.New("llm: model output was truncated")
	// ErrStream: the stream ended early or carried an error event.
	ErrStream = errors.New("llm: stream failed")
)

// City is a row of the cities table, shown to the model so it uses codes.
type City struct {
	Code string
	Name string
}

// SegmentRequest asks for an audience segment.
type SegmentRequest struct {
	Brief  string
	Cities []City // valid city codes; also the validation set
}

// SegmentProposal is the (possibly still invalid) answer to a SegmentRequest.
type SegmentProposal struct {
	Segment             segment.Node
	UnsupportedCriteria []string
	// Issues are the validation problems left after the last attempt. Empty
	// means Segment is valid.
	Issues []segment.Issue
	// Raw is the model's last tool input, as received.
	Raw json.RawMessage
}

// Valid reports whether the proposal passed validation.
func (p SegmentProposal) Valid() bool { return len(p.Issues) == 0 }

// ContentRequest asks for message content.
type ContentRequest struct {
	Brief    string
	Channels []content.Channel
	// MaxValueLen is passed to the template validator (see content.Options).
	MaxValueLen map[string]int
}

// ContentProposal is the (possibly still invalid) answer to a ContentRequest.
// Fields of channels that were not requested are empty.
type ContentProposal struct {
	SMSBody      string
	EmailSubject string
	EmailBody    string
	// Issues holds errors and warnings left after the last attempt.
	Issues []content.Issue
	Raw    json.RawMessage
}

// Valid reports whether the proposal has no error-severity issue.
func (p ContentProposal) Valid() bool { return !content.HasErrors(p.Issues) }

// Delta types.
const (
	DeltaPartial = "delta"  // a piece of the tool input JSON
	DeltaRepair  = "repair" // the previous attempt failed; a new one starts
)

// ContentDelta is one stream event for the UI (SSE `delta` and `repair`).
type ContentDelta struct {
	Type    string
	Attempt int // 1-based attempt the event belongs to
	// PartialJSON is set for DeltaPartial: the next fragment of the tool input.
	PartialJSON string
	// Issues is set for DeltaRepair: why the previous attempt is retried.
	Issues []content.Issue
}

// Attempt outcomes.
const (
	OutcomeValid      = "valid"
	OutcomeInvalid    = "invalid"    // parsed, failed validation
	OutcomeUnparsable = "unparsable" // not the expected JSON
	OutcomeTimeout    = "timeout"
	OutcomeError      = "error" // transport, API or stream failure
)

// Attempt describes one model call. The campaign service stores one
// llm_calls row per attempt (Phase 6; this package does not touch the DB).
type Attempt struct {
	Number       int  // 1-based
	Repair       bool // true for every attempt after the first
	Outcome      string
	Raw          json.RawMessage // model tool input, nil if none arrived
	Issues       json.RawMessage // validation issues as JSON, nil if none
	Err          string          // set for timeout and error outcomes
	Model        string
	InputTokens  int
	OutputTokens int
	Latency      time.Duration
}

// Usage sums the attempts of one Provider call.
type Usage struct {
	Provider     string
	Model        string
	InputTokens  int
	OutputTokens int
	Attempts     []Attempt
}

// Kind is the kind of an LLM call; it is also llm_calls.kind.
type Kind string

const (
	KindSegment Kind = "segment"
	KindContent Kind = "content"
)
