//go:build integration

package httpapi_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"smartcampaigncomposer/internal/campaign"
	ct "smartcampaigncomposer/internal/campaign/campaigntest"
	"smartcampaigncomposer/internal/config"
	"smartcampaigncomposer/internal/httpapi"
	"smartcampaigncomposer/internal/llm"
	"smartcampaigncomposer/internal/llm/mock"
)

type api struct {
	t   *testing.T
	env *ct.Env
	srv *httptest.Server
}

func newAPI(t *testing.T, opts ...mock.Option) *api {
	t.Helper()
	e := ct.New(t, opts...)
	return serve(t, e)
}

func serve(t *testing.T, e *ct.Env) *api {
	t.Helper()
	mux := http.NewServeMux()
	httpapi.Routes(mux, httpapi.Config{
		Service: e.Svc, StreamInterval: 40 * time.Millisecond,
		LLM: config.LLM{Provider: config.LLMProviderMock, Model: "claude-sonnet-5-5", APIKey: "super-secret-key"},
	})
	a := &api{t: t, env: e, srv: httptest.NewServer(mux)}
	t.Cleanup(a.srv.Close)
	return a
}

type response struct {
	Status int
	Header http.Header
	Body   []byte
}

func (r response) json(t *testing.T, v any) {
	t.Helper()
	if err := json.Unmarshal(r.Body, v); err != nil {
		t.Fatalf("response is not JSON: %v\n%s", err, r.Body)
	}
}

func (r response) errorCode(t *testing.T) (string, map[string]any) {
	t.Helper()
	var b struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Details any    `json:"details"`
		} `json:"error"`
	}
	r.json(t, &b)
	if b.Error.Code == "" || b.Error.Message == "" {
		t.Fatalf("not an error body: %s", r.Body)
	}
	return b.Error.Code, map[string]any{"message": b.Error.Message, "details": b.Error.Details}
}

func (a *api) do(method, path string, body any) response {
	a.t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(b)
	case []byte:
		rd = bytes.NewReader(b)
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			a.t.Fatal(err)
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, a.srv.URL+path, rd)
	if err != nil {
		a.t.Fatal(err)
	}
	if rd != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	return response{Status: resp.StatusCode, Header: resp.Header, Body: raw}
}

func (a *api) mustJSON(method, path string, body any, want int, v any) {
	a.t.Helper()
	r := a.do(method, path, body)
	if r.Status != want {
		a.t.Fatalf("%s %s = %d, want %d: %s", method, path, r.Status, want, r.Body)
	}
	if v != nil {
		r.json(a.t, v)
	}
}

type sseEvent struct {
	Name string
	Data json.RawMessage
}

func parseSSE(t *testing.T, raw []byte) []sseEvent {
	t.Helper()
	var out []sseEvent
	for _, block := range strings.Split(strings.TrimSpace(string(raw)), "\n\n") {
		if block == "" {
			continue
		}
		lines := strings.Split(block, "\n")
		if len(lines) != 2 || !strings.HasPrefix(lines[0], "event: ") || !strings.HasPrefix(lines[1], "data: ") {
			t.Fatalf("malformed SSE block: %q", block)
		}
		data := strings.TrimPrefix(lines[1], "data: ")
		if !json.Valid([]byte(data)) {
			t.Fatalf("SSE data is not JSON: %q", data)
		}
		out = append(out, sseEvent{Name: strings.TrimPrefix(lines[0], "event: "), Data: json.RawMessage(data)})
	}
	return out
}

func names(evs []sseEvent) string {
	var s []string
	for i, e := range evs {
		if i > 0 && evs[i-1].Name == e.Name {
			continue
		}
		s = append(s, e.Name)
	}
	return strings.Join(s, ",")
}

// ── the whole flow ───────────────────────────────────────────────────────────

func TestAPI_WholeFlow(t *testing.T) {
	a := newAPI(t)

	var c campaign.Campaign
	a.mustJSON("POST", "/api/v1/campaigns", map[string]any{"name": "Sepet", "brief": "İstanbul'da sepeti bırakanlar", "channels": []string{"sms", "email"}}, 201, &c)
	if c.Status != "draft" || c.ID == "" {
		t.Fatalf("campaign = %+v", c)
	}
	base := "/api/v1/campaigns/" + c.ID

	var seg campaign.SegmentResult
	a.mustJSON("POST", base+"/segment/generate", nil, 200, &seg)
	if !seg.Saved || seg.SegmentVersion != 1 || seg.Audience.Matched != 4 || seg.Explanation == "" || len(seg.UnsupportedCriteria) != 1 {
		t.Fatalf("segment = %+v", seg)
	}

	// Content over SSE.
	r := a.do("POST", base+"/content/generate", nil)
	if r.Status != 200 || r.Header.Get("Content-Type") != "text/event-stream" || r.Header.Get("Cache-Control") != "no-store" || r.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("SSE response = %d %v", r.Status, r.Header)
	}
	evs := parseSSE(t, r.Body)
	if names(evs) != "delta,validation,done" {
		t.Fatalf("events = %s", names(evs))
	}
	var joined strings.Builder
	for _, e := range evs {
		if e.Name != "delta" {
			continue
		}
		var d struct {
			Attempt     int    `json:"attempt"`
			PartialJSON string `json:"partial_json"`
		}
		_ = json.Unmarshal(e.Data, &d)
		if d.Attempt != 1 {
			t.Errorf("attempt = %d", d.Attempt)
		}
		joined.WriteString(d.PartialJSON)
	}
	var streamed map[string]string
	if err := json.Unmarshal([]byte(joined.String()), &streamed); err != nil || streamed["sms_body"] != ct.SMSBody {
		t.Errorf("the deltas must add up to the model's JSON: %q (%v)", joined.String(), err)
	}
	var done campaign.ContentResult
	_ = json.Unmarshal(evs[len(evs)-1].Data, &done)
	if !done.Saved || done.ContentVersion != 1 || done.Status != "content_ready" {
		t.Fatalf("done = %+v", done)
	}
	var val struct {
		Valid  bool `json:"valid"`
		Saved  bool `json:"saved"`
		Issues []any
	}
	_ = json.Unmarshal(evs[len(evs)-2].Data, &val)
	if !val.Valid || !val.Saved {
		t.Errorf("validation event = %+v", val)
	}

	var prev campaign.PreviewResult
	a.mustJSON("GET", base+"/content/preview", nil, 200, &prev)
	if prev.Sample.SMS.Text != "Merhaba Ayşe, sepetin seni bekliyor." || prev.Stats["email"].Recipients != 2 {
		t.Errorf("preview = %+v", prev)
	}
	a.mustJSON("GET", base+"/content/preview?user_id="+itoa(a.env.Users.Zeynep), nil, 200, &prev)
	if prev.Sample.UserID != a.env.Users.Zeynep {
		t.Errorf("sample user = %d", prev.Sample.UserID)
	}
	var aud campaign.AudienceView
	a.mustJSON("GET", base+"/audience", nil, 200, &aud)
	if aud.Matched != 4 || aud.Channels["sms"].Eligible != 1 {
		t.Errorf("audience = %+v", aud)
	}

	var ok campaign.ApproveResult
	a.mustJSON("POST", base+"/approve", map[string]int{"segment_version": 1, "content_version": 1}, 200, &ok)
	if ok.Status != "sending" || ok.DeliveriesCreated != 3 {
		t.Fatalf("approve = %+v", ok)
	}
	a.mustJSON("POST", base+"/approve", map[string]int{"segment_version": 1, "content_version": 1}, 200, &ok)
	if !ok.Replayed {
		t.Errorf("second approve = %+v", ok)
	}

	var st campaign.Stats
	a.mustJSON("GET", base+"/stats", nil, 200, &st)
	if st.Totals.Total != 3 || st.InProgress != 3 || st.Status != "sending" {
		t.Errorf("stats = %+v", st)
	}
	var page campaign.DeliveryPage
	a.mustJSON("GET", base+"/deliveries?channel=sms", nil, 200, &page)
	if len(page.Items) != 1 {
		t.Fatalf("deliveries = %+v", page)
	}
	var att struct{ Items []campaign.AttemptItem }
	a.mustJSON("GET", base+"/deliveries/"+page.Items[0].ID+"/attempts", nil, 200, &att)
	if att.Items == nil || len(att.Items) != 0 {
		t.Errorf("attempts = %+v", att)
	}

	var list struct{ Items []campaign.Campaign }
	a.mustJSON("GET", "/api/v1/campaigns", nil, 200, &list)
	if len(list.Items) != 1 || list.Items[0].ID != c.ID {
		t.Errorf("list = %+v", list)
	}

	var cancelled campaign.Campaign
	a.mustJSON("POST", base+"/cancel", nil, 200, &cancelled)
	if cancelled.Status != "cancelled" {
		t.Errorf("cancel = %+v", cancelled)
	}
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

func TestAPI_InfoNeverExposesTheKey(t *testing.T) {
	a := newAPI(t)
	r := a.do("GET", "/api/v1/info", nil)
	var m map[string]any
	r.json(t, &m)
	if r.Status != 200 || m["llm_provider"] != "mock" || m["auth"] != "none" || m["demo"] != true || strings.Contains(string(r.Body), "super-secret") {
		t.Errorf("info = %s", r.Body)
	}
}

// ── errors ───────────────────────────────────────────────────────────────────

func TestAPI_ErrorMapping(t *testing.T) {
	a := newAPI(t)
	var c campaign.Campaign
	a.mustJSON("POST", "/api/v1/campaigns", map[string]any{"name": "n", "brief": "b", "channels": []string{"sms"}}, 201, &c)
	base := "/api/v1/campaigns/" + c.ID
	a.mustJSON("POST", base+"/segment/generate", nil, 200, nil)
	missing := "/api/v1/campaigns/00000000-0000-0000-0000-000000000000"

	cases := []struct {
		name         string
		method, path string
		body         any
		status       int
		code         string
	}{
		{"invalid create", "POST", "/api/v1/campaigns", map[string]any{"name": "", "brief": "b", "channels": []string{"sms"}}, 400, "BAD_REQUEST"},
		{"unknown field", "POST", "/api/v1/campaigns", `{"name":"a","brief":"b","channels":["sms"],"admin":true}`, 400, "BAD_REQUEST"},
		{"trailing data", "POST", "/api/v1/campaigns", `{"name":"a","brief":"b","channels":["sms"]} {}`, 400, "BAD_REQUEST"},
		{"not json", "POST", "/api/v1/campaigns", `name=a`, 400, "BAD_REQUEST"},
		{"empty body", "POST", "/api/v1/campaigns", nil, 400, "BAD_REQUEST"},
		{"oversized body", "POST", "/api/v1/campaigns", `{"name":"` + strings.Repeat("a", 2<<20) + `"}`, 400, "BAD_REQUEST"},
		{"unknown campaign", "GET", missing, nil, 404, "NOT_FOUND"},
		{"malformed id", "GET", "/api/v1/campaigns/abc", nil, 404, "NOT_FOUND"},
		{"stats of unknown", "GET", missing + "/stats", nil, 404, "NOT_FOUND"},
		{"stream of unknown", "GET", missing + "/stream", nil, 404, "NOT_FOUND"},
		{"sse before segment", "POST", "/api/v1/campaigns/" + a.newCampaign() + "/content/generate", nil, 409, "INVALID_STATE"},
		{"stale segment", "PUT", base + "/segment", map[string]any{"segment": json.RawMessage(ct.Segment), "base_segment_version": 0}, 409, "VERSION_MISMATCH"},
		{"invalid segment", "PUT", base + "/segment", map[string]any{"segment": map[string]any{"op": "and", "children": []any{}}, "base_segment_version": 1}, 422, "VALIDATION_FAILED"},
		{"invalid content", "PUT", base + "/content", map[string]any{"sms_body": "Selam {{surname}}", "base_content_version": 0}, 422, "VALIDATION_FAILED"},
		{"approve without content", "POST", base + "/approve", map[string]int{"segment_version": 1, "content_version": 0}, 409, "INVALID_STATE"},
		{"cancel a draft", "POST", "/api/v1/campaigns/" + a.newCampaign() + "/cancel", nil, 409, "INVALID_STATE"},
		{"bad user id", "GET", base + "/content/preview?user_id=abc", nil, 400, "BAD_REQUEST"},
		{"bad filter", "GET", base + "/deliveries?status=weird", nil, 400, "BAD_REQUEST"},
		{"unknown delivery", "GET", base + "/deliveries/00000000-0000-0000-0000-000000000000/attempts", nil, 404, "NOT_FOUND"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := a.do(tc.method, tc.path, tc.body)
			if r.Status != tc.status {
				t.Fatalf("status = %d, want %d: %.300s", r.Status, tc.status, r.Body)
			}
			if ct := r.Header.Get("Content-Type"); ct != "application/json" {
				t.Errorf("content type = %q (an error before the stream starts must be plain JSON)", ct)
			}
			if code, _ := r.errorCode(t); code != tc.code {
				t.Errorf("code = %s, want %s", code, tc.code)
			}
		})
	}

	t.Run("method not allowed", func(t *testing.T) {
		if r := a.do("DELETE", base, nil); r.Status != http.StatusMethodNotAllowed {
			t.Errorf("status = %d", r.Status)
		}
	})
	t.Run("unknown route", func(t *testing.T) {
		if r := a.do("GET", "/api/v1/nothing", nil); r.Status != http.StatusNotFound {
			t.Errorf("status = %d", r.Status)
		}
	})
	t.Run("validation details carry the issues", func(t *testing.T) {
		r := a.do("PUT", base+"/segment", map[string]any{"segment": json.RawMessage(`{"op":"and","children":[{"field":"city","op":"in","values":["atlantis"]}]}`), "base_segment_version": 1})
		_, e := r.errorCode(t)
		issues, _ := e["details"].([]any)
		if len(issues) != 1 || issues[0].(map[string]any)["code"] != "unknown_city" || !strings.HasPrefix(issues[0].(map[string]any)["path"].(string), "$.") {
			t.Errorf("details = %v", e["details"])
		}
	})
}

func (a *api) newCampaign() string {
	a.t.Helper()
	var c campaign.Campaign
	a.mustJSON("POST", "/api/v1/campaigns", map[string]any{"name": "n", "brief": "b", "channels": []string{"sms"}}, 201, &c)
	return c.ID
}

func TestAPI_ApprovalRejections(t *testing.T) {
	t.Run("recipient limit", func(t *testing.T) {
		a := newAPI(t)
		a.env.Exec(`UPDATE users SET first_name = 'Şükrüoğlu-Karahanlıoğlu' WHERE id = $1`, a.env.Users.Ayse)
		c := a.env.Ready("sms")
		// Replace the content with one that is only a warning at template level.
		a.mustJSON("PUT", "/api/v1/campaigns/"+c.ID+"/content", map[string]any{"sms_body": strings.Repeat("a", 54) + " {{first_name}}", "base_content_version": c.ContentVersion}, 200, nil)
		r := a.do("POST", "/api/v1/campaigns/"+c.ID+"/approve", map[string]int{"segment_version": c.SegmentVersion, "content_version": c.ContentVersion + 1})
		code, e := r.errorCode(t)
		d, _ := e["details"].(map[string]any)
		if r.Status != 422 || code != "RECIPIENT_LIMIT_EXCEEDED" || d["count"] != float64(1) || len(d["samples"].([]any)) != 1 {
			t.Errorf("%d %s %v", r.Status, code, e)
		}
	})
	t.Run("empty audience", func(t *testing.T) {
		a := newAPI(t)
		c := a.env.Ready()
		a.env.Exec(`UPDATE user_consents SET status = 'revoked'`)
		r := a.do("POST", "/api/v1/campaigns/"+c.ID+"/approve", map[string]int{"segment_version": c.SegmentVersion, "content_version": c.ContentVersion})
		if code, _ := r.errorCode(t); r.Status != 422 || code != "EMPTY_AUDIENCE" {
			t.Errorf("%d %s", r.Status, r.Body)
		}
	})
	t.Run("already approved with other versions", func(t *testing.T) {
		a := newAPI(t)
		c := a.env.Ready()
		a.mustJSON("POST", "/api/v1/campaigns/"+c.ID+"/approve", map[string]int{"segment_version": c.SegmentVersion, "content_version": c.ContentVersion}, 200, nil)
		r := a.do("POST", "/api/v1/campaigns/"+c.ID+"/approve", map[string]int{"segment_version": 9, "content_version": 9})
		if code, _ := r.errorCode(t); r.Status != 409 || code != "ALREADY_APPROVED" {
			t.Errorf("%d %s", r.Status, r.Body)
		}
	})
}

func TestAPI_ModelFailuresMapToGatewayErrors(t *testing.T) {
	t.Run("backend error is a 502 without internals", func(t *testing.T) {
		a := newAPI(t, mock.WithScenario(func(int, llm.Turn) (json.RawMessage, error) { return nil, errors.New("secret upstream detail") }))
		id := a.newCampaign()
		r := a.do("POST", "/api/v1/campaigns/"+id+"/segment/generate", nil)
		if code, _ := r.errorCode(t); r.Status != 502 || code != "LLM_FAILED" || strings.Contains(string(r.Body), "secret") {
			t.Errorf("%d %s", r.Status, r.Body)
		}
	})
	t.Run("timeout is a 504", func(t *testing.T) {
		e := ct.New(t)
		e.WithLLM(llm.Config{Timeout: 30 * time.Millisecond}, mock.New(mock.WithDelay(2*time.Second), mock.WithScenario(ct.Scenario)))
		a := serve(t, e)
		id := a.newCampaign()
		r := a.do("POST", "/api/v1/campaigns/"+id+"/segment/generate", nil)
		if code, _ := r.errorCode(t); r.Status != 504 || code != "LLM_TIMEOUT" {
			t.Errorf("%d %s", r.Status, r.Body)
		}
	})
}

func TestAPI_InternalErrorsAreOpaque(t *testing.T) {
	a := newAPI(t)
	a.env.Pool.Close() // every query now fails
	r := a.do("GET", "/api/v1/campaigns", nil)
	code, e := r.errorCode(t)
	if r.Status != 500 || code != "INTERNAL" || e["message"] != "iç sunucu hatası" {
		t.Errorf("%d %s", r.Status, r.Body)
	}
}

// ── SSE ──────────────────────────────────────────────────────────────────────

func TestAPI_ContentStreamAnnouncesARepair(t *testing.T) {
	var calls atomic.Int32
	a := newAPI(t, mock.WithScenario(func(n int, turn llm.Turn) (json.RawMessage, error) {
		if turn.Kind == llm.KindSegment {
			return ct.Scenario(n, turn)
		}
		if calls.Add(1) == 1 {
			return json.RawMessage(`{"sms_body":"Selam {{nope}}"}`), nil
		}
		return ct.Scenario(n, turn)
	}))
	id := a.newCampaign()
	a.mustJSON("POST", "/api/v1/campaigns/"+id+"/segment/generate", nil, 200, nil)
	r := a.do("POST", "/api/v1/campaigns/"+id+"/content/generate", nil)
	evs := parseSSE(t, r.Body)
	if names(evs) != "delta,repair,delta,validation,done" {
		t.Fatalf("events = %s", names(evs))
	}
	for _, e := range evs {
		if e.Name == "repair" {
			var d struct {
				Attempt int `json:"attempt"`
				Issues  []struct{ Code string }
			}
			_ = json.Unmarshal(e.Data, &d)
			if d.Attempt != 2 || len(d.Issues) == 0 || d.Issues[0].Code != "unknown_variable" {
				t.Errorf("repair event = %s", e.Data)
			}
		}
	}
}

func TestAPI_ContentStreamErrorAfterTheStreamStarted(t *testing.T) {
	var calls atomic.Int32
	a := newAPI(t, mock.WithScenario(func(n int, turn llm.Turn) (json.RawMessage, error) {
		if turn.Kind == llm.KindSegment {
			return ct.Scenario(n, turn)
		}
		if calls.Add(1) == 1 {
			return json.RawMessage(`{"sms_body":"Selam {{nope}}"}`), nil
		}
		return nil, llm.ErrStream
	}))
	id := a.newCampaign()
	a.mustJSON("POST", "/api/v1/campaigns/"+id+"/segment/generate", nil, 200, nil)
	r := a.do("POST", "/api/v1/campaigns/"+id+"/content/generate", nil)
	if r.Status != 200 {
		t.Fatalf("status = %d: the stream had started, so the failure is an event", r.Status)
	}
	evs := parseSSE(t, r.Body)
	if names(evs) != "delta,repair,error" {
		t.Fatalf("events = %s", names(evs))
	}
	var p struct{ Code string }
	_ = json.Unmarshal(evs[len(evs)-1].Data, &p)
	if p.Code != "LLM_FAILED" {
		t.Errorf("error event = %s", evs[len(evs)-1].Data)
	}
}

func TestAPI_ContentStreamWithErrorsIsReportedNotSaved(t *testing.T) {
	a := newAPI(t, mock.WithScenario(func(n int, turn llm.Turn) (json.RawMessage, error) {
		if turn.Kind == llm.KindSegment {
			return ct.Scenario(n, turn)
		}
		return json.RawMessage(`{"sms_body":"Selam {{nope}}"}`), nil
	}))
	id := a.newCampaign()
	a.mustJSON("POST", "/api/v1/campaigns/"+id+"/segment/generate", nil, 200, nil)
	evs := parseSSE(t, a.do("POST", "/api/v1/campaigns/"+id+"/content/generate", nil).Body)
	// First attempt plus two repairs, all rejected.
	if names(evs) != "delta,repair,delta,repair,delta,validation,done" {
		t.Fatalf("events = %s", names(evs))
	}
	var v struct {
		Valid, Saved bool
	}
	_ = json.Unmarshal(evs[len(evs)-2].Data, &v)
	if v.Valid || v.Saved {
		t.Errorf("validation = %+v", v)
	}
}

func TestAPI_StatsStream(t *testing.T) {
	a := newAPI(t)
	c := a.env.Ready()
	a.mustJSON("POST", "/api/v1/campaigns/"+c.ID+"/approve", map[string]int{"segment_version": c.SegmentVersion, "content_version": c.ContentVersion}, 200, nil)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", a.srv.URL+"/api/v1/campaigns/"+c.ID+"/stream", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("%d %v", resp.StatusCode, resp.Header)
	}

	rd := bufio.NewReader(resp.Body)
	next := func() sseEvent {
		t.Helper()
		var name, data string
		for {
			line, err := rd.ReadString('\n')
			if err != nil {
				t.Fatalf("stream ended early: %v", err)
			}
			line = strings.TrimRight(line, "\n")
			switch {
			case strings.HasPrefix(line, "event: "):
				name = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				data = strings.TrimPrefix(line, "data: ")
			case line == "":
				return sseEvent{Name: name, Data: json.RawMessage(data)}
			}
		}
	}

	first := next()
	var st campaign.Stats
	_ = json.Unmarshal(first.Data, &st)
	if first.Name != "stats" || st.Totals.Total != 3 || st.Finished {
		t.Fatalf("first event = %s %s", first.Name, first.Data)
	}
	// More snapshots follow on the interval, and they follow the data.
	a.env.Exec(`UPDATE deliveries SET status = 'cancelled', final_reason = 'campaign_cancelled' WHERE campaign_id = $1`, c.ID)
	a.env.Exec(`UPDATE campaigns SET status = 'completed', completed_at = now() WHERE id = $1`, c.ID)
	for range 100 {
		ev := next()
		if ev.Name == "end" {
			var e struct{ Status string }
			_ = json.Unmarshal(ev.Data, &e)
			if e.Status != "completed" || !st.Finished {
				t.Errorf("end = %s, last stats finished = %v", ev.Data, st.Finished)
			}
			// The server closes the stream after `end`.
			if _, err := rd.ReadByte(); !errors.Is(err, io.EOF) {
				t.Errorf("stream must close after end, got %v", err)
			}
			return
		}
		if ev.Name != "stats" {
			t.Fatalf("event = %s", ev.Name)
		}
		_ = json.Unmarshal(ev.Data, &st)
	}
	t.Fatal("no end event")
}

func TestAPI_StatsStreamStopsWhenTheClientLeaves(t *testing.T) {
	a := newAPI(t)
	c := a.env.Ready()
	a.mustJSON("POST", "/api/v1/campaigns/"+c.ID+"/approve", map[string]int{"segment_version": c.SegmentVersion, "content_version": c.ContentVersion}, 200, nil)
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "GET", a.srv.URL+"/api/v1/campaigns/"+c.ID+"/stream", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 16)
	_, _ = resp.Body.Read(buf)
	cancel()
	_ = resp.Body.Close()
	done := make(chan struct{})
	go func() { a.srv.CloseClientConnections(); a.srv.Close(); close(done) }() // blocks while a handler still runs
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the stream handler did not stop after the client left")
	}
}
