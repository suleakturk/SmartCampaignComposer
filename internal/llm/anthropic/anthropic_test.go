package anthropic_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"errors"

	"smartcampaigncomposer/internal/content"
	"smartcampaigncomposer/internal/llm"
	"smartcampaigncomposer/internal/llm/anthropic"
)

// server records request bodies and answers from a handler.
type server struct {
	*httptest.Server
	mu     sync.Mutex
	bodies []map[string]any
	keys   []string
}

func newServer(t *testing.T, h func(n int, w http.ResponseWriter, r *http.Request)) *server {
	t.Helper()
	s := &server{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		s.mu.Lock()
		s.bodies = append(s.bodies, m)
		s.keys = append(s.keys, r.Header.Get("X-Api-Key"))
		n := len(s.bodies)
		s.mu.Unlock()
		h(n, w, r)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *server) requests() []map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]map[string]any(nil), s.bodies...)
}

func backend(t *testing.T, url string) *anthropic.Backend {
	t.Helper()
	b, err := anthropic.New(anthropic.Config{APIKey: "test-key", Model: "claude-sonnet-5-5", BaseURL: url})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func serveSSE(body []byte) func(int, http.ResponseWriter, *http.Request) {
	return func(_ int, w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write(body)
	}
}

func contentTurn() llm.Turn {
	return llm.Turn{
		Kind: llm.KindContent, System: "sys", User: "brief", Stream: true,
		Tool: llm.Tool{Name: llm.ContentToolName, Properties: map[string]any{"sms_body": map[string]any{"type": "string"}}, Required: []string{"sms_body"}},
	}
}

func TestNew_Validates(t *testing.T) {
	if _, err := anthropic.New(anthropic.Config{Model: "m"}); err == nil {
		t.Error("empty key must fail")
	}
	if _, err := anthropic.New(anthropic.Config{APIKey: "k"}); err == nil {
		t.Error("empty model must fail")
	}
}

func TestStream_ParsesFixture(t *testing.T) {
	srv := newServer(t, serveSSE(fixture(t, "content_stream.sse")))
	turn := contentTurn()
	var parts []string
	turn.OnDelta = func(s string) { parts = append(parts, s) }

	out, err := backend(t, srv.URL).Generate(context.Background(), turn)
	if err != nil {
		t.Fatal(err)
	}
	if out.ToolUseID != "toolu_01ABC" || out.Model != "claude-sonnet-5-5" || out.InputTokens != 412 || out.OutputTokens != 97 {
		t.Errorf("output = %+v", out)
	}
	// Only the tool input is forwarded (not the text block), without empty fragments.
	if len(parts) != 3 || strings.Join(parts, "") != string(out.Input) {
		t.Errorf("parts = %q, input = %s", parts, out.Input)
	}
	var in map[string]string
	if err := json.Unmarshal(out.Input, &in); err != nil {
		t.Fatalf("input is not JSON: %v: %s", err, out.Input)
	}
	if in["sms_body"] != "Merhaba {{first_name}}, sepetin seni bekliyor." || in["email_body"] != "Merhaba {{first_name}},\n\nÜrünler seni bekliyor." {
		t.Errorf("input = %v", in)
	}
}

func TestStream_RequestShape(t *testing.T) {
	srv := newServer(t, serveSSE(fixture(t, "content_stream.sse")))
	turn := contentTurn()
	turn.History = []llm.Exchange{{ToolUseID: "toolu_prev", Input: json.RawMessage(`{"sms_body":"x"}`), Feedback: "bad: [issue]"}}
	if _, err := backend(t, srv.URL).Generate(context.Background(), turn); err != nil {
		t.Fatal(err)
	}
	req := srv.requests()[0]
	if req["model"] != "claude-sonnet-5-5" || req["stream"] != true {
		t.Errorf("model/stream = %v / %v", req["model"], req["stream"])
	}
	if srv.keys[0] != "test-key" {
		t.Errorf("api key header = %q", srv.keys[0])
	}
	tc := req["tool_choice"].(map[string]any)
	if tc["type"] != "tool" || tc["name"] != "submit_content" {
		t.Errorf("tool_choice = %v", tc)
	}
	tools := req["tools"].([]any)
	schema := tools[0].(map[string]any)["input_schema"].(map[string]any)
	if len(tools) != 1 || schema["type"] != "object" || schema["required"].([]any)[0] != "sms_body" {
		t.Errorf("tools = %v", tools)
	}
	if sys := req["system"].([]any)[0].(map[string]any)["text"]; sys != "sys" {
		t.Errorf("system = %v", sys)
	}

	// brief, assistant tool call, then the error result for that call.
	msgs := req["messages"].([]any)
	if len(msgs) != 3 {
		t.Fatalf("messages = %d, want 3", len(msgs))
	}
	asst := msgs[1].(map[string]any)
	use := asst["content"].([]any)[0].(map[string]any)
	if asst["role"] != "assistant" || use["type"] != "tool_use" || use["id"] != "toolu_prev" || use["name"] != "submit_content" {
		t.Errorf("assistant message = %v", asst)
	}
	if in := use["input"].(map[string]any); in["sms_body"] != "x" {
		t.Errorf("replayed input = %v", in)
	}
	res := msgs[2].(map[string]any)["content"].([]any)[0].(map[string]any)
	if res["type"] != "tool_result" || res["tool_use_id"] != "toolu_prev" || res["is_error"] != true || res["content"] == nil {
		t.Errorf("tool result = %v", res)
	}
}

func TestStream_ErrorEvent(t *testing.T) {
	body := `event: message_start
data: {"type":"message_start","message":{"id":"m","type":"message","role":"assistant","model":"claude-sonnet-5-5","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":5,"output_tokens":1}}}

event: error
data: {"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}

`
	srv := newServer(t, serveSSE([]byte(body)))
	out, err := backend(t, srv.URL).Generate(context.Background(), contentTurn())
	if !errors.Is(err, llm.ErrStream) || !strings.Contains(err.Error(), "Overloaded") {
		t.Fatalf("err = %v", err)
	}
	if out.InputTokens != 5 {
		t.Errorf("tokens seen before the error must be kept: %+v", out)
	}
}

func TestStream_CutOffBeforeMessageStop(t *testing.T) {
	full := string(fixture(t, "content_stream.sse"))
	cut := full[:strings.Index(full, "event: message_delta")]
	srv := newServer(t, serveSSE([]byte(cut)))
	_, err := backend(t, srv.URL).Generate(context.Background(), contentTurn())
	if !errors.Is(err, llm.ErrStream) {
		t.Fatalf("err = %v", err)
	}
}

func TestStream_MaxTokensIsTruncation(t *testing.T) {
	full := string(fixture(t, "content_stream.sse"))
	srv := newServer(t, serveSSE([]byte(strings.Replace(full, `"stop_reason":"tool_use"`, `"stop_reason":"max_tokens"`, 1))))
	if _, err := backend(t, srv.URL).Generate(context.Background(), contentTurn()); !errors.Is(err, llm.ErrTruncated) {
		t.Fatalf("err = %v", err)
	}
}

func TestStream_NoToolCall(t *testing.T) {
	full := string(fixture(t, "content_stream.sse"))
	i := strings.Index(full, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":1")
	j := strings.Index(full, "event: message_delta")
	srv := newServer(t, serveSSE([]byte(full[:i]+full[j:])))
	if _, err := backend(t, srv.URL).Generate(context.Background(), contentTurn()); !errors.Is(err, llm.ErrNoToolCall) {
		t.Fatalf("err = %v", err)
	}
}

func TestStream_EmptyToolInput(t *testing.T) {
	full := string(fixture(t, "content_stream.sse"))
	i := strings.Index(full, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":1,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{")
	j := strings.Index(full, "event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":1")
	srv := newServer(t, serveSSE([]byte(full[:i]+full[j:])))
	out, err := backend(t, srv.URL).Generate(context.Background(), contentTurn())
	if err != nil || string(out.Input) != "{}" {
		t.Fatalf("err = %v, input = %s", err, out.Input)
	}
}

func TestSegment_NonStreaming(t *testing.T) {
	srv := newServer(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(fixture(t, "segment_response.json"))
	})
	turn := llm.Turn{Kind: llm.KindSegment, System: "s", User: "u", Tool: llm.Tool{Name: llm.SegmentToolName, Properties: map[string]any{}}}
	out, err := backend(t, srv.URL).Generate(context.Background(), turn)
	if err != nil {
		t.Fatal(err)
	}
	if out.ToolUseID != "toolu_02XYZ" || out.InputTokens != 530 || out.OutputTokens != 61 || !strings.Contains(string(out.Input), `"within_days":30`) {
		t.Errorf("output = %+v / %s", out, out.Input)
	}
	if srv.requests()[0]["stream"] != nil {
		t.Error("segment calls must not stream")
	}
}

func TestSegment_MaxTokensAndTextOnly(t *testing.T) {
	for name, tc := range map[string]struct {
		body string
		want error
	}{
		"max_tokens": {`{"id":"m","type":"message","role":"assistant","model":"x","content":[{"type":"tool_use","id":"t","name":"submit_segment","input":{"segment":{}}}],"stop_reason":"max_tokens","usage":{"input_tokens":1,"output_tokens":2}}`, llm.ErrTruncated},
		"text only":  {`{"id":"m","type":"message","role":"assistant","model":"x","content":[{"type":"text","text":"Tamam"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":2}}`, llm.ErrNoToolCall},
		"other tool": {`{"id":"m","type":"message","role":"assistant","model":"x","content":[{"type":"tool_use","id":"t","name":"other","input":{}}],"stop_reason":"tool_use","usage":{"input_tokens":1,"output_tokens":2}}`, llm.ErrNoToolCall},
	} {
		t.Run(name, func(t *testing.T) {
			srv := newServer(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.body))
			})
			turn := llm.Turn{Kind: llm.KindSegment, Tool: llm.Tool{Name: llm.SegmentToolName, Properties: map[string]any{}}}
			if _, err := backend(t, srv.URL).Generate(context.Background(), turn); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestHTTPErrors_AreNotRetriedByTheSDK(t *testing.T) {
	for _, status := range []int{400, 401, 429, 500, 529} {
		srv := newServer(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"type":"error","error":{"type":"api_error","message":"nope"}}`))
		})
		turn := llm.Turn{Kind: llm.KindSegment, Tool: llm.Tool{Name: llm.SegmentToolName, Properties: map[string]any{}}}
		if _, err := backend(t, srv.URL).Generate(context.Background(), turn); err == nil {
			t.Errorf("status %d: want error", status)
		}
		if n := len(srv.requests()); n != 1 {
			t.Errorf("status %d: %d requests; the SDK must not retry behind the attempt records", status, n)
		}
	}
}

// End to end through Engine: invalid answer on the wire, repair request
// carrying the feedback, valid second answer.
func TestEngine_RepairOverTheWire(t *testing.T) {
	bad := strings.ReplaceAll(string(fixture(t, "content_stream.sse")), "Merhaba {{first_na", "Merhaba {{surname}} {{first_na")
	good := string(fixture(t, "content_stream.sse"))
	srv := newServer(t, func(n int, w http.ResponseWriter, r *http.Request) {
		if n == 1 {
			serveSSE([]byte(bad))(n, w, r)
			return
		}
		serveSSE([]byte(good))(n, w, r)
	})
	e := llm.NewEngine(backend(t, srv.URL), llm.Config{Timeout: 5 * time.Second, MaxRepairAttempts: 2})
	var kinds []string
	p, u, err := e.StreamContent(context.Background(),
		llm.ContentRequest{Brief: "sepet", Channels: []content.Channel{content.SMS, content.Email}},
		func(d llm.ContentDelta) {
			if len(kinds) == 0 || kinds[len(kinds)-1] != d.Type {
				kinds = append(kinds, d.Type)
			}
		})
	if err != nil || !p.Valid() {
		t.Fatalf("err = %v, issues = %v", err, p.Issues)
	}
	if len(u.Attempts) != 2 || u.Provider != "anthropic" || u.Model != "claude-sonnet-5-5" || u.InputTokens != 824 {
		t.Errorf("usage = %+v", u)
	}
	if strings.Join(kinds, ",") != "delta,repair,delta" {
		t.Errorf("event kinds = %v", kinds)
	}
	msgs := srv.requests()[1]["messages"].([]any)
	res := msgs[2].(map[string]any)["content"].([]any)[0].(map[string]any)
	if len(msgs) != 3 || !strings.Contains(res["content"].([]any)[0].(map[string]any)["text"].(string), content.CodeUnknownVariable) {
		t.Errorf("repair request = %v", msgs)
	}
}

func TestEngine_Timeout(t *testing.T) {
	srv := newServer(t, func(_ int, w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	})
	e := llm.NewEngine(backend(t, srv.URL), llm.Config{Timeout: 50 * time.Millisecond, MaxRepairAttempts: 2})
	start := time.Now()
	_, u, err := e.GenerateSegment(context.Background(), llm.SegmentRequest{Brief: "x"})
	if !errors.Is(err, llm.ErrTimeout) || time.Since(start) > 3*time.Second {
		t.Fatalf("err = %v after %v", err, time.Since(start))
	}
	if len(u.Attempts) != 1 || u.Attempts[0].Outcome != llm.OutcomeTimeout {
		t.Errorf("attempts = %+v", u.Attempts)
	}
}

func TestEngine_TimeoutInTheMiddleOfAStream(t *testing.T) {
	srv := newServer(t, func(_ int, w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		full := string(fixture(t, "content_stream.sse"))
		_, _ = w.Write([]byte(full[:strings.Index(full, "event: ping")]))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	e := llm.NewEngine(backend(t, srv.URL), llm.Config{Timeout: 100 * time.Millisecond, MaxRepairAttempts: 2})
	_, _, err := e.StreamContent(context.Background(), llm.ContentRequest{Brief: "x", Channels: []content.Channel{content.SMS}}, nil)
	if !errors.Is(err, llm.ErrTimeout) {
		t.Fatalf("err = %v", err)
	}
}
