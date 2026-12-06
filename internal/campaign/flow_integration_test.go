//go:build integration

package campaign_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"smartcampaigncomposer/internal/campaign"
	ct "smartcampaigncomposer/internal/campaign/campaigntest"
	"smartcampaigncomposer/internal/content"
	"smartcampaigncomposer/internal/llm"
	"smartcampaigncomposer/internal/llm/mock"
)

var bg = context.Background()

func wantCode(t *testing.T, err error, code campaign.Code) *campaign.Error {
	t.Helper()
	var ce *campaign.Error
	if !errors.As(err, &ce) {
		t.Fatalf("err = %v, want a campaign.Error with code %s", err, code)
	}
	if ce.Code != code {
		t.Fatalf("code = %s (%s), want %s", ce.Code, ce.Message, code)
	}
	return ce
}

func create(t *testing.T, e *ct.Env, channels ...string) campaign.Campaign {
	t.Helper()
	c, err := e.Svc.Create(bg, campaign.CreateInput{Name: "Sepet", Brief: "İstanbul'da sepeti bırakanlar", Channels: channels})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestCreate_ValidatesAndNormalises(t *testing.T) {
	e := ct.New(t)
	c, err := e.Svc.Create(bg, campaign.CreateInput{Name: "  A  ", Brief: " b ", Channels: []string{"sms", "email", "sms"}})
	if err != nil {
		t.Fatal(err)
	}
	if c.Name != "A" || c.Brief != "b" || c.Status != campaign.StatusDraft || len(c.Channels) != 2 || c.Channels[0] != "email" {
		t.Errorf("campaign = %+v", c)
	}
	for name, in := range map[string]campaign.CreateInput{
		"empty name":       {Name: " ", Brief: "b", Channels: []string{"sms"}},
		"empty brief":      {Name: "a", Brief: "", Channels: []string{"sms"}},
		"no channels":      {Name: "a", Brief: "b"},
		"unknown channel":  {Name: "a", Brief: "b", Channels: []string{"sms", "push"}},
		"name too long":    {Name: strings.Repeat("a", campaign.MaxNameLen+1), Brief: "b", Channels: []string{"sms"}},
		"brief too long":   {Name: "a", Brief: strings.Repeat("b", campaign.MaxBriefLen+1), Channels: []string{"sms"}},
		"whitespace brief": {Name: "a", Brief: "\n\t ", Channels: []string{"email"}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := e.Svc.Create(bg, in)
			_ = wantCode(t, err, campaign.CodeBadRequest)
		})
	}
	if n := e.Count(`SELECT count(*) FROM campaigns`); n != 1 {
		t.Errorf("campaigns = %d, rejected input must not insert", n)
	}
}

func TestGetListAndUnknownIds(t *testing.T) {
	e := ct.New(t)
	a := create(t, e, "sms")
	b := create(t, e, "email")
	list, err := e.Svc.List(bg, 10)
	if err != nil || len(list) != 2 || list[0].ID != b.ID || list[1].ID != a.ID {
		t.Fatalf("list = %v (%v), want newest first", list, err)
	}
	for _, id := range []string{"nope", "00000000-0000-0000-0000-000000000000", "' OR 1=1 --"} {
		_, err := e.Svc.Get(bg, id)
		_ = wantCode(t, err, campaign.CodeNotFound)
	}
}

// ── segment ──────────────────────────────────────────────────────────────────

func TestGenerateSegment_SavesValidProposalAndRecordsTheCall(t *testing.T) {
	e := ct.New(t)
	c := create(t, e, "sms", "email")
	res, err := e.Svc.GenerateSegment(bg, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Saved || res.SegmentVersion != 1 || res.Status != campaign.StatusSegmentReady || res.Explanation == "" {
		t.Fatalf("result = %+v", res)
	}
	if len(res.UnsupportedCriteria) != 1 || len(res.Validation) != 0 {
		t.Errorf("unsupported = %v, validation = %v", res.UnsupportedCriteria, res.Validation)
	}
	a := res.Audience
	if a.Matched != 4 || a.ReachableAny != 2 {
		t.Errorf("matched = %d, reachable = %d, want 4 and 2", a.Matched, a.ReachableAny)
	}
	if got := a.Channels["sms"]; got != (campaign.ChannelAudience{Eligible: 1, NoConsent: 1, MissingAddress: 1, InvalidAddress: 1}) {
		t.Errorf("sms buckets = %+v", got)
	}
	if got := a.Channels["email"]; got != (campaign.ChannelAudience{Eligible: 2, NoConsent: 1, MissingAddress: 0, InvalidAddress: 1}) {
		t.Errorf("email buckets = %+v", got)
	}
	if len(a.Samples) != 4 || a.Samples[0]["sms"] != "eligible" || a.Samples[1]["sms"] != "missing_address" || a.Samples[2]["email"] != "invalid_address" {
		t.Errorf("samples = %v", a.Samples)
	}

	stored, _ := e.Svc.Get(bg, c.ID)
	if stored.SegmentVersion != 1 || stored.SegmentExplanation == nil || len(stored.Segment) == 0 {
		t.Errorf("stored = %+v", stored)
	}
	if n := e.Count(`SELECT count(*) FROM llm_calls WHERE campaign_id = $1 AND kind = 'segment' AND outcome = 'valid'
		AND provider = 'mock' AND attempt = 1 AND raw_output IS NOT NULL AND latency_ms IS NOT NULL`, c.ID); n != 1 {
		t.Errorf("valid llm_calls rows = %d, want 1", n)
	}

	// Generating again replaces the segment and bumps the version.
	res, err = e.Svc.GenerateSegment(bg, c.ID)
	if err != nil || res.SegmentVersion != 2 {
		t.Fatalf("second generation: version %d, err %v", res.SegmentVersion, err)
	}
}

func TestGenerateSegment_InvalidProposalIsReturnedNotStored(t *testing.T) {
	bad := `{"segment":{"op":"and","children":[{"field":"city","op":"in","values":["atlantis"]}]},"unsupported_criteria":[]}`
	e := ct.New(t, mock.WithScenario(func(int, llm.Turn) (json.RawMessage, error) { return json.RawMessage(bad), nil }))
	c := create(t, e, "sms")
	res, err := e.Svc.GenerateSegment(bg, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if res.Saved || len(res.Validation) == 0 || res.Audience != nil || res.Status != campaign.StatusDraft || res.SegmentVersion != 0 {
		t.Fatalf("result = %+v", res)
	}
	if !strings.Contains(string(res.Segment), "atlantis") {
		t.Errorf("the rejected segment must be returned for editing: %s", res.Segment)
	}
	stored, _ := e.Svc.Get(bg, c.ID)
	if len(stored.Segment) != 0 || stored.SegmentVersion != 0 {
		t.Errorf("nothing may be stored: %+v", stored)
	}
	// 1 call + 2 repairs, every one recorded as invalid.
	if n := e.Count(`SELECT count(*) FROM llm_calls WHERE campaign_id = $1 AND outcome = 'invalid' AND validation_errors IS NOT NULL`, c.ID); n != 3 {
		t.Errorf("invalid llm_calls = %d, want 3", n)
	}
	if n := e.Count(`SELECT count(*) FROM llm_calls WHERE campaign_id = $1 AND attempt = 3`, c.ID); n != 1 {
		t.Errorf("attempt numbers are not 1..3")
	}
}

func TestGenerateSegment_BrokenOutputIsKeptForDiagnosis(t *testing.T) {
	e := ct.New(t, mock.WithScenario(func(int, llm.Turn) (json.RawMessage, error) { return json.RawMessage(`Elbette! {"segment":`), nil }))
	c := create(t, e, "sms")
	res, err := e.Svc.GenerateSegment(bg, c.ID)
	if err != nil || res.Saved || len(res.Validation) == 0 {
		t.Fatalf("result = %+v, err = %v", res, err)
	}
	// Not JSON, yet stored (as a JSON string) and recorded as invalid.
	if n := e.Count(`SELECT count(*) FROM llm_calls WHERE campaign_id = $1 AND outcome = 'invalid'
		AND jsonb_typeof(raw_output) = 'string' AND validation_errors IS NOT NULL`, c.ID); n != 3 {
		t.Errorf("rows for unparsable output = %d, want 3", n)
	}
}

func TestGenerateSegment_ModelFailures(t *testing.T) {
	t.Run("timeout", func(t *testing.T) {
		e := ct.New(t)
		e.WithLLM(llm.Config{Timeout: 30 * time.Millisecond, MaxRepairAttempts: 2}, mock.New(mock.WithDelay(2*time.Second), mock.WithScenario(ct.Scenario)))
		c := create(t, e, "sms")
		_, err := e.Svc.GenerateSegment(bg, c.ID)
		_ = wantCode(t, err, campaign.CodeLLMTimeout)
		if n := e.Count(`SELECT count(*) FROM llm_calls WHERE campaign_id = $1 AND outcome = 'error'`, c.ID); n != 1 {
			t.Errorf("timeout must be recorded as an error row, got %d", n)
		}
	})
	t.Run("backend error", func(t *testing.T) {
		e := ct.New(t, mock.WithScenario(func(int, llm.Turn) (json.RawMessage, error) { return nil, errors.New("boom") }))
		c := create(t, e, "sms")
		ce := wantCode(t, mustErr(e.Svc.GenerateSegment(bg, c.ID)), campaign.CodeLLMFailed)
		if strings.Contains(ce.Message, "boom") {
			t.Errorf("provider error text must not reach the client: %q", ce.Message)
		}
	})
}

func mustErr[T any](_ T, err error) error { return err }

func TestGenerateSegment_FrozenCampaign(t *testing.T) {
	e := ct.New(t)
	c := e.Ready()
	if _, err := e.Svc.Approve(bg, c.ID, campaign.ApproveInput{SegmentVersion: c.SegmentVersion, ContentVersion: c.ContentVersion}); err != nil {
		t.Fatal(err)
	}
	_ = wantCode(t, mustErr(e.Svc.GenerateSegment(bg, c.ID)), campaign.CodeInvalidState)
	_ = wantCode(t, mustErr(e.Svc.GenerateContent(bg, c.ID, nil)), campaign.CodeInvalidState)
	_ = wantCode(t, mustErr(e.Svc.PutSegment(bg, c.ID, campaign.PutSegmentInput{Segment: json.RawMessage(ct.Segment)})), campaign.CodeInvalidState)
	_ = wantCode(t, mustErr(e.Svc.PutContent(bg, c.ID, campaign.PutContentInput{SMSBody: "x"})), campaign.CodeInvalidState)
}

func TestPutSegment(t *testing.T) {
	e := ct.New(t)
	c := create(t, e, "sms")
	put := func(seg string, base int) (campaign.SegmentResult, error) {
		return e.Svc.PutSegment(bg, c.ID, campaign.PutSegmentInput{Segment: json.RawMessage(seg), BaseSegmentVersion: base})
	}

	res, err := put(`{"op":"and","children":[{"field":"city","op":"eq","values":["ankara"]}]}`, 0)
	if err != nil || res.SegmentVersion != 1 || res.Audience.Matched != 1 || res.Status != campaign.StatusSegmentReady {
		t.Fatalf("put: %+v, %v", res, err)
	}
	// Stale base version.
	ce := wantCode(t, mustErr(put(ct.Segment, 0)), campaign.CodeVersionMismatch)
	if d, _ := ce.Details.(map[string]int); d["current_segment_version"] != 1 {
		t.Errorf("details = %v", ce.Details)
	}
	for name, seg := range map[string]string{
		"unknown city":   `{"op":"and","children":[{"field":"city","op":"in","values":["atlantis"]}]}`,
		"unknown field":  `{"op":"and","children":[{"field":"salary","op":"in","values":["x"]}]}`,
		"unknown key":    `{"op":"and","children":[{"field":"city","op":"in","values":["ankara"],"sql":"1=1"}]}`,
		"not json":       `{"op":`,
		"empty group":    `{"op":"and","children":[]}`,
		"days too large": `{"op":"and","children":[{"field":"cart_add","op":"performed","within_days":9999}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			ce := wantCode(t, mustErr(put(seg, 1)), campaign.CodeValidationFailed)
			if ce.Details == nil {
				t.Error("issues must be returned in details")
			}
		})
	}
	stored, _ := e.Svc.Get(bg, c.ID)
	if stored.SegmentVersion != 1 {
		t.Errorf("rejected edits must not change the version: %d", stored.SegmentVersion)
	}
}

func TestSegmentEditReturnsCampaignToSegmentReady(t *testing.T) {
	e := ct.New(t)
	c := e.Ready()
	res, err := e.Svc.PutSegment(bg, c.ID, campaign.PutSegmentInput{
		Segment: json.RawMessage(ct.Segment), BaseSegmentVersion: c.SegmentVersion})
	if err != nil || res.Status != campaign.StatusSegmentReady {
		t.Fatalf("%+v, %v", res, err)
	}
	// content_ready is required for approval; the old content must be re-saved.
	_, err = e.Svc.Approve(bg, c.ID, campaign.ApproveInput{SegmentVersion: res.SegmentVersion, ContentVersion: c.ContentVersion})
	_ = wantCode(t, err, campaign.CodeInvalidState)
}

// ── content ──────────────────────────────────────────────────────────────────

func TestGenerateContent_StreamsAndSaves(t *testing.T) {
	e := ct.New(t)
	c := create(t, e, "sms", "email")
	if _, err := e.Svc.GenerateSegment(bg, c.ID); err != nil {
		t.Fatal(err)
	}
	var deltas []llm.ContentDelta
	res, err := e.Svc.GenerateContent(bg, c.ID, func(d llm.ContentDelta) { deltas = append(deltas, d) })
	if err != nil {
		t.Fatal(err)
	}
	if !res.Saved || res.ContentVersion != 1 || res.Status != campaign.StatusContentReady || res.SMSBody != ct.SMSBody || res.EmailSubject != ct.EmailSubject {
		t.Fatalf("result = %+v", res)
	}
	if len(deltas) < 2 {
		t.Errorf("deltas = %d", len(deltas))
	}
	if n := e.Count(`SELECT count(*) FROM llm_calls WHERE campaign_id = $1 AND kind = 'content' AND outcome = 'valid'`, c.ID); n != 1 {
		t.Errorf("content llm_calls = %d", n)
	}
}

func TestGenerateContent_NeedsASegment(t *testing.T) {
	e := ct.New(t)
	c := create(t, e, "sms")
	_ = wantCode(t, mustErr(e.Svc.GenerateContent(bg, c.ID, nil)), campaign.CodeInvalidState)
	_ = wantCode(t, mustErr(e.Svc.PutContent(bg, c.ID, campaign.PutContentInput{SMSBody: "x"})), campaign.CodeInvalidState)
	if n := e.Count(`SELECT count(*) FROM llm_calls`); n != 0 {
		t.Errorf("no model call without a segment, got %d", n)
	}
}

func TestGenerateContent_RepairThenSave(t *testing.T) {
	var calls atomic.Int32
	e := ct.New(t, mock.WithScenario(func(n int, t llm.Turn) (json.RawMessage, error) {
		if t.Kind == llm.KindSegment {
			return ct.Scenario(n, t)
		}
		if calls.Add(1) == 1 {
			return json.RawMessage(`{"sms_body":"Hemen gir: https://evil.example/x"}`), nil // link not in the brief
		}
		return ct.Scenario(n, t)
	}))
	c := create(t, e, "sms")
	if _, err := e.Svc.GenerateSegment(bg, c.ID); err != nil {
		t.Fatal(err)
	}
	var kinds []string
	res, err := e.Svc.GenerateContent(bg, c.ID, func(d llm.ContentDelta) {
		if len(kinds) == 0 || kinds[len(kinds)-1] != d.Type {
			kinds = append(kinds, d.Type)
		}
	})
	if err != nil || !res.Saved || res.SMSBody != ct.SMSBody {
		t.Fatalf("%+v, %v", res, err)
	}
	if strings.Join(kinds, ",") != "delta,repair,delta" {
		t.Errorf("events = %v", kinds)
	}
	if n := e.Count(`SELECT count(*) FROM llm_calls WHERE campaign_id = $1 AND kind = 'content' AND outcome = 'invalid' AND attempt = 1`, c.ID); n != 1 {
		t.Errorf("the rejected first attempt must be recorded")
	}
}

func TestGenerateContent_ExhaustedRepairIsNotSaved(t *testing.T) {
	e := ct.New(t, mock.WithScenario(func(n int, t llm.Turn) (json.RawMessage, error) {
		if t.Kind == llm.KindSegment {
			return ct.Scenario(n, t)
		}
		return json.RawMessage(`{"sms_body":"Merhaba {{surname}}"}`), nil
	}))
	c := create(t, e, "sms")
	if _, err := e.Svc.GenerateSegment(bg, c.ID); err != nil {
		t.Fatal(err)
	}
	res, err := e.Svc.GenerateContent(bg, c.ID, nil)
	if err != nil || res.Saved || !content.HasErrors(res.Validation) || res.SMSBody == "" {
		t.Fatalf("%+v, %v", res, err)
	}
	stored, _ := e.Svc.Get(bg, c.ID)
	if stored.ContentVersion != 0 || stored.SMSBody != nil || stored.Status != campaign.StatusSegmentReady {
		t.Errorf("stored = %+v", stored)
	}
}

func TestPutContent(t *testing.T) {
	e := ct.New(t)
	c := create(t, e, "sms")
	if _, err := e.Svc.GenerateSegment(bg, c.ID); err != nil {
		t.Fatal(err)
	}
	put := func(in campaign.PutContentInput) (campaign.ContentResult, error) {
		return e.Svc.PutContent(bg, c.ID, in)
	}

	res, err := put(campaign.PutContentInput{SMSBody: "Selam {{first_name}}!", BaseContentVersion: 0})
	if err != nil || res.ContentVersion != 1 || res.Status != campaign.StatusContentReady || !res.Saved {
		t.Fatalf("%+v, %v", res, err)
	}
	_ = wantCode(t, mustErr(put(campaign.PutContentInput{SMSBody: "yine", BaseContentVersion: 0})), campaign.CodeVersionMismatch)

	for name, in := range map[string]campaign.PutContentInput{
		"unknown variable":    {SMSBody: "Selam {{surname}}", BaseContentVersion: 1},
		"empty":               {SMSBody: "  ", BaseContentVersion: 1},
		"link not in brief":   {SMSBody: "Gel: https://evil.example", BaseContentVersion: 1},
		"coupon not in brief": {SMSBody: "Kupon kodu: ABC123", BaseContentVersion: 1},
		"too long":            {SMSBody: strings.Repeat("a", 161), BaseContentVersion: 1},
		"unrequested channel": {SMSBody: "Selam", EmailSubject: "konu", BaseContentVersion: 1},
	} {
		t.Run(name, func(t *testing.T) {
			ce := wantCode(t, mustErr(put(in)), campaign.CodeValidationFailed)
			if ce.Details == nil {
				t.Error("issues missing")
			}
		})
	}
	stored, _ := e.Svc.Get(bg, c.ID)
	if stored.ContentVersion != 1 || deref(stored.SMSBody) != "Selam {{first_name}}!" || stored.EmailBody != nil {
		t.Errorf("rejected edits changed the campaign: %+v", stored)
	}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func TestPutContent_WarningsAreSavedAndReturned(t *testing.T) {
	e := ct.New(t)
	c := create(t, e, "sms")
	if _, err := e.Svc.GenerateSegment(bg, c.ID); err != nil {
		t.Fatal(err)
	}
	// 75 characters of GSM-7 text plus a name: over 70 units if a recipient's
	// data forces UCS-2 (Ayşe does), within 160 otherwise -> a warning.
	body := strings.Repeat("a", 60) + " {{first_name}} " + strings.Repeat("b", 5)
	res, err := e.Svc.PutContent(bg, c.ID, campaign.PutContentInput{SMSBody: body})
	if err != nil || !res.Saved || len(res.Validation) == 0 || content.HasErrors(res.Validation) {
		t.Fatalf("%+v, %v", res, err)
	}
}

func TestPutContent_UsesRealMaximumValueLengths(t *testing.T) {
	e := ct.New(t)
	c := create(t, e, "sms")
	if _, err := e.Svc.GenerateSegment(bg, c.ID); err != nil {
		t.Fatal(err)
	}
	// The longest first name in the segment is "Zeynep" (6), not the default 30:
	// 150 fixed GSM-7 characters + 6 fits in 160, with the default (30) it would not.
	body := strings.Repeat("a", 150) + "{{first_name}}"
	if _, err := e.Svc.PutContent(bg, c.ID, campaign.PutContentInput{SMSBody: body}); err != nil {
		t.Fatalf("the real maximum must be used: %v", err)
	}
	e.Exec(`UPDATE users SET first_name = $1 WHERE id = $2`, strings.Repeat("x", 25), e.Users.Ali)
	_, err := e.Svc.PutContent(bg, c.ID, campaign.PutContentInput{SMSBody: body, BaseContentVersion: 1})
	_ = wantCode(t, err, campaign.CodeValidationFailed)
}

// ── preview ──────────────────────────────────────────────────────────────────

func TestPreview(t *testing.T) {
	e := ct.New(t)
	c := e.Ready()
	p, err := e.Svc.Preview(bg, c.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if p.Sample == nil || p.Sample.UserID != e.Users.Ayse || p.Sample.SMS == nil || p.Sample.Email == nil {
		t.Fatalf("sample = %+v", p.Sample)
	}
	// "Ayşe" forces UCS-2.
	if s := p.Sample.SMS; s.Text != "Merhaba Ayşe, sepetin seni bekliyor." || s.Encoding != "UCS2" || s.Limit != 70 || s.Units != 36 || len(s.Issues) != 0 {
		t.Errorf("sms = %+v", s)
	}
	if em := p.Sample.Email; em.Subject != ct.EmailSubject || !strings.HasPrefix(em.Body, "Merhaba Ayşe,") {
		t.Errorf("email = %+v", em)
	}
	if st := p.Stats["sms"]; st.Recipients != 1 || st.UCS2 != 1 || st.GSM7 != 0 || st.MaxUnits != 36 || st.Violations != 0 {
		t.Errorf("sms stats = %+v", st)
	}
	if st := p.Stats["email"]; st.Recipients != 2 || st.Violations != 0 {
		t.Errorf("email stats = %+v", st)
	}

	p, err = e.Svc.Preview(bg, c.ID, e.Users.Zeynep)
	if err != nil || p.Sample.UserID != e.Users.Zeynep || p.Sample.SMS.Encoding != "GSM7" {
		t.Fatalf("Zeynep: %+v, %v", p.Sample, err)
	}
	_ = wantCode(t, mustErr(e.Svc.Preview(bg, c.ID, 99999)), campaign.CodeBadRequest)
	d := create(t, e, "sms")
	_ = wantCode(t, mustErr(e.Svc.Preview(bg, d.ID, 0)), campaign.CodeInvalidState)
}

func TestPreview_ReportsViolationsPerRecipient(t *testing.T) {
	e := ct.New(t)
	c := e.Ready("sms")
	e.Exec(`UPDATE users SET first_name = '' WHERE id = $1`, e.Users.Ayse)
	p, err := e.Svc.Preview(bg, c.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	st := p.Stats["sms"]
	if st.Recipients != 1 || st.Violations != 1 || st.ViolationSamples[0].Code != campaign.CodeMissingValue || st.ViolationSamples[0].UserID != e.Users.Ayse {
		t.Errorf("stats = %+v", st)
	}
}
