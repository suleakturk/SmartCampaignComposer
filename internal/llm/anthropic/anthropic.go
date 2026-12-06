// Package anthropic is the llm.Backend for the Claude API (anthropic-sdk-go).
// Every call forces one tool, so the answer is a JSON object that matches the
// tool's input schema. The schema fixes the shape only; meaning is checked by
// llm.Engine with the domain validators (D-04).
package anthropic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	sdk "github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"

	"smartcampaigncomposer/internal/llm"
)

// Config configures the backend.
type Config struct {
	APIKey string
	Model  string
	// BaseURL overrides the API address (tests point it at a local server).
	BaseURL    string
	HTTPClient *http.Client
}

// Output size limits per call kind.
const (
	segmentMaxTokens = 2048
	contentMaxTokens = 4096
)

// Backend implements llm.Backend.
type Backend struct {
	client sdk.Client
	model  string
}

var _ llm.Backend = (*Backend)(nil)

// New returns a Backend. The SDK's own retries are turned off: a retry would
// hide latency and cost from the attempt records and the repair accounting.
func New(cfg Config) (*Backend, error) {
	if cfg.APIKey == "" {
		return nil, errors.New("anthropic: API key is empty")
	}
	if cfg.Model == "" {
		return nil, errors.New("anthropic: model is empty")
	}
	opts := []option.RequestOption{option.WithAPIKey(cfg.APIKey), option.WithMaxRetries(0)}
	if cfg.BaseURL != "" {
		opts = append(opts, option.WithBaseURL(cfg.BaseURL))
	}
	if cfg.HTTPClient != nil {
		opts = append(opts, option.WithHTTPClient(cfg.HTTPClient))
	}
	return &Backend{client: sdk.NewClient(opts...), model: cfg.Model}, nil
}

// Name implements llm.Backend.
func (b *Backend) Name() string { return "anthropic" }

// Generate implements llm.Backend.
func (b *Backend) Generate(ctx context.Context, t llm.Turn) (llm.Output, error) {
	params := b.params(t)
	if t.Stream {
		return b.stream(ctx, params, t)
	}
	msg, err := b.client.Messages.New(ctx, params)
	if err != nil {
		return llm.Output{}, fmt.Errorf("anthropic: %w", err)
	}
	out := llm.Output{
		Model:        msg.Model,
		InputTokens:  int(msg.Usage.InputTokens),
		OutputTokens: int(msg.Usage.OutputTokens),
	}
	if msg.StopReason == sdk.StopReasonMaxTokens {
		return out, llm.ErrTruncated
	}
	for _, c := range msg.Content {
		if c.Type == "tool_use" && c.Name == t.Tool.Name {
			out.ToolUseID, out.Input = c.ID, c.Input
			return out, nil
		}
	}
	return out, llm.ErrNoToolCall
}

func (b *Backend) params(t llm.Turn) sdk.MessageNewParams {
	maxTokens := int64(segmentMaxTokens)
	if t.Kind == llm.KindContent {
		maxTokens = contentMaxTokens
	}
	msgs := []sdk.MessageParam{sdk.NewUserMessage(sdk.NewTextBlock(t.User))}
	for _, ex := range t.History {
		msgs = append(msgs,
			sdk.NewAssistantMessage(sdk.NewToolUseBlock(ex.ToolUseID, ex.Input, t.Tool.Name)),
			sdk.NewUserMessage(sdk.NewToolResultBlock(ex.ToolUseID, ex.Feedback, true)),
		)
	}
	return sdk.MessageNewParams{
		Model:     b.model,
		MaxTokens: maxTokens,
		System:    []sdk.TextBlockParam{{Text: t.System}},
		Messages:  msgs,
		Tools: []sdk.ToolUnionParam{sdk.ToolUnionParamOfTool(sdk.ToolInputSchemaParam{
			Properties: t.Tool.Properties,
			Required:   t.Tool.Required,
		}, t.Tool.Name)},
		ToolChoice: sdk.ToolChoiceParamOfTool(t.Tool.Name),
	}
}

// stream reads the SSE stream, forwards tool input fragments and rebuilds
// the tool input from them. Any end that is not a normal message_stop with a
// complete tool call is an error: a partial answer is never validated.
func (b *Backend) stream(ctx context.Context, params sdk.MessageNewParams, t llm.Turn) (llm.Output, error) {
	s := b.client.Messages.NewStreaming(ctx, params)
	defer func() { _ = s.Close() }()

	var out llm.Output
	var input []byte
	var inTool, stopped bool
	var stopReason sdk.StopReason
	for s.Next() {
		ev := s.Current()
		switch ev.Type {
		case "message_start":
			out.Model = ev.Message.Model
			out.InputTokens = int(ev.Message.Usage.InputTokens)
			out.OutputTokens = int(ev.Message.Usage.OutputTokens)
		case "content_block_start":
			if ev.ContentBlock.Type == "tool_use" && ev.ContentBlock.Name == t.Tool.Name {
				inTool, out.ToolUseID = true, ev.ContentBlock.ID
			}
		case "content_block_delta":
			if inTool && ev.Delta.Type == "input_json_delta" {
				input = append(input, ev.Delta.PartialJSON...)
				if t.OnDelta != nil && ev.Delta.PartialJSON != "" {
					t.OnDelta(ev.Delta.PartialJSON)
				}
			}
		case "content_block_stop":
			inTool = false
		case "message_delta":
			stopReason = ev.Delta.StopReason
			if ev.Usage.OutputTokens > 0 {
				out.OutputTokens = int(ev.Usage.OutputTokens)
			}
			if ev.Usage.InputTokens > 0 {
				out.InputTokens = int(ev.Usage.InputTokens)
			}
		case "message_stop":
			stopped = true
		}
	}
	if err := s.Err(); err != nil {
		return out, fmt.Errorf("%w: %w", llm.ErrStream, err)
	}
	if !stopped {
		return out, fmt.Errorf("%w: ended before message_stop", llm.ErrStream)
	}
	if stopReason == sdk.StopReasonMaxTokens {
		return out, llm.ErrTruncated
	}
	if out.ToolUseID == "" {
		return out, llm.ErrNoToolCall
	}
	if len(input) == 0 {
		input = []byte("{}") // the API sends no fragment for an empty input
	}
	out.Input = json.RawMessage(input)
	return out, nil
}
