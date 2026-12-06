package llm

import (
	"context"
	"encoding/json"
)

// Backend makes a single model call that must answer through one tool. It
// knows nothing about validation or repair; Engine owns those.
type Backend interface {
	Name() string
	Generate(ctx context.Context, t Turn) (Output, error)
}

// Tool is the tool the model must call. Properties is a JSON Schema
// "properties" object.
type Tool struct {
	Name        string
	Description string
	Properties  map[string]any
	Required    []string
}

// Turn is one model call: the prompt, the tool, and the failed attempts so
// far (each answered with its validation feedback).
type Turn struct {
	Kind   Kind
	System string
	User   string // the prompt that carries the brief
	Tool   Tool
	// History lists earlier failed attempts, oldest first. A backend replays
	// each as an assistant tool call followed by an error tool result.
	History []Exchange
	// Stream asks the backend to stream; OnDelta then receives raw tool
	// input fragments. Both are ignored by backends that cannot stream.
	Stream  bool
	OnDelta func(partialJSON string)

	// Structured inputs, for backends that do not read the prompt (mock).
	Brief    string
	Channels []string
	Cities   []City
}

// Exchange is one failed attempt and what the model is told about it.
type Exchange struct {
	ToolUseID string
	Input     json.RawMessage
	Feedback  string // JSON text with the validation issues
}

// Output is the model's tool input and what the call cost.
type Output struct {
	ToolUseID    string
	Input        json.RawMessage
	Model        string
	InputTokens  int
	OutputTokens int
}
