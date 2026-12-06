//go:build integration

package campaign_test

import (
	"fmt"
	"testing"

	"smartcampaigncomposer/internal/campaign"
	ct "smartcampaigncomposer/internal/campaign/campaigntest"
)

// approvedWithRows approves a campaign and rewrites its three deliveries into
// the states a worker would leave, so the read models can be checked without
// running a worker.
func approvedWithRows(t *testing.T) (*ct.Env, campaign.Campaign) {
	t.Helper()
	e := ct.New(t)
	c := e.Ready()
	if _, err := approve(e, c); err != nil {
		t.Fatal(err)
	}
	return e, c
}

func TestStats_Breakdowns(t *testing.T) {
	e, c := approvedWithRows(t)
	// Make 6 more rows so every reason can appear.
	e.Exec(`
		INSERT INTO deliveries (id, campaign_id, user_id, channel, recipient, subject, body, sms_encoding, sms_units,
		       personalization, payload_hash, deadline_at, created_at, status, next_attempt_at, updated_at)
		SELECT gen_random_uuid(), $1, u.id, 'sms', '+9055' || u.id, NULL, 'x', 'GSM7', 1, '{}', repeat('a', 64),
		       now() + interval '30 minutes', now(), 'pending', now(), now()
		FROM users u WHERE u.id NOT IN (SELECT user_id FROM deliveries WHERE campaign_id = $1 AND channel = 'sms')`, c.ID)
	rows := e.Count(`SELECT count(*) FROM deliveries WHERE channel = 'sms'`)
	if rows != 6 {
		t.Fatalf("sms rows = %d", rows)
	}
	ids := func() []string {
		rs, err := e.Pool.Query(bg, `SELECT id::text FROM deliveries WHERE channel = 'sms' ORDER BY id`)
		if err != nil {
			t.Fatal(err)
		}
		defer rs.Close()
		var out []string
		for rs.Next() {
			var id string
			_ = rs.Scan(&id)
			out = append(out, id)
		}
		return out
	}()
	set := func(id, status, reason string, attempts int) {
		e.Exec(`UPDATE deliveries SET status = $2, final_reason = NULLIF($3, ''), attempt_count = $4,
		        provider_message_id = CASE WHEN $2 = 'sent' THEN 'm-' || id::text END,
		        sent_at = CASE WHEN $2 = 'sent' THEN now() END WHERE id = $1`, id, status, reason, attempts)
	}
	set(ids[0], "sent", "sent", 1)
	set(ids[1], "failed", "rejected", 1)
	set(ids[2], "failed", "retry_deadline_exceeded", 0) // never attempted
	set(ids[3], "failed", "retry_deadline_exceeded", 3)
	set(ids[4], "skipped", "consent_revoked", 0)
	set(ids[5], "cancelled", "cancelled_outcome_unknown", 1)

	st, err := e.Svc.Stats(bg, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if st.Status != campaign.StatusSending || st.Totals.Total != 8 || st.Channels["sms"].Total != 6 || st.Channels["email"].Total != 2 {
		t.Fatalf("totals = %+v", st)
	}
	sms := st.Channels["sms"].ByStatus
	if sms["sent"] != 1 || sms["failed"] != 3 || sms["skipped"] != 1 || sms["cancelled"] != 1 || sms["pending"] != 0 {
		t.Errorf("sms by status = %v", sms)
	}
	if st.FailedByReason["rejected"] != 1 || st.FailedByReason["retry_deadline_exceeded"] != 2 || st.FailedByReason["attempts_exhausted"] != 0 {
		t.Errorf("failed_by_reason = %v", st.FailedByReason)
	}
	if st.DeadlineNeverAttempted != 1 {
		t.Errorf("deadline_never_attempted = %d, want 1", st.DeadlineNeverAttempted)
	}
	if st.SkippedByReason["consent_revoked"] != 1 || st.CancelledByReason["cancelled_outcome_unknown"] != 1 || st.CancelledByReason["campaign_cancelled"] != 0 {
		t.Errorf("skipped = %v, cancelled = %v", st.SkippedByReason, st.CancelledByReason)
	}
	if st.InProgress != 2 || st.Finished {
		t.Errorf("in_progress = %d, finished = %v (the two e-mails are pending)", st.InProgress, st.Finished)
	}
	if tp := st.Throughput["sms"]; tp.SentLastMinute != 1 || tp.PerSecondLast10s != 0.1 {
		t.Errorf("throughput = %+v", tp)
	}
	if _, ok := st.Throughput["email"]; !ok || st.Channels["email"].ByStatus["pending"] != 2 {
		t.Errorf("email = %+v", st.Channels["email"])
	}

	// Finished: nothing in progress and the campaign is over.
	e.Exec(`UPDATE deliveries SET status = 'cancelled', final_reason = 'campaign_cancelled' WHERE channel = 'email'`)
	e.Exec(`UPDATE campaigns SET status = 'completed', completed_at = now() WHERE id = $1`, c.ID)
	if st, _ = e.Svc.Stats(bg, c.ID); !st.Finished || st.InProgress != 0 {
		t.Errorf("finished = %v, in_progress = %d", st.Finished, st.InProgress)
	}
}

func TestStats_EmptyForACampaignWithoutDeliveries(t *testing.T) {
	e := ct.New(t)
	c := create(t, e, "sms", "email")
	st, err := e.Svc.Stats(bg, c.ID)
	if err != nil || st.Totals.Total != 0 || len(st.Channels) != 2 || st.Finished || st.Status != campaign.StatusDraft {
		t.Fatalf("%+v, %v", st, err)
	}
	_ = wantCode(t, mustErr(e.Svc.Stats(bg, "00000000-0000-0000-0000-000000000000")), campaign.CodeNotFound)
}

func TestDeliveries_FiltersAndPaging(t *testing.T) {
	e, c := approvedWithRows(t)
	e.Exec(`UPDATE deliveries SET status = 'failed', final_reason = 'rejected', attempt_count = 1 WHERE channel = 'email'`)

	all := map[string]bool{}
	cursor := ""
	pages := 0
	for {
		p, err := e.Svc.Deliveries(bg, c.ID, campaign.DeliveryFilter{Limit: 2, Cursor: cursor})
		if err != nil {
			t.Fatal(err)
		}
		pages++
		for _, d := range p.Items {
			if all[d.ID] {
				t.Errorf("delivery %s on two pages", d.ID)
			}
			all[d.ID] = true
		}
		if p.NextCursor == "" {
			break
		}
		cursor = p.NextCursor
	}
	if len(all) != 3 || pages != 2 {
		t.Errorf("rows = %d over %d pages, want 3 over 2", len(all), pages)
	}

	list := func(f campaign.DeliveryFilter) []campaign.DeliveryItem {
		p, err := e.Svc.Deliveries(bg, c.ID, f)
		if err != nil {
			t.Fatal(err)
		}
		return p.Items
	}
	if n := len(list(campaign.DeliveryFilter{Channel: "email"})); n != 2 {
		t.Errorf("email = %d", n)
	}
	if n := len(list(campaign.DeliveryFilter{Status: "failed", FinalReason: "rejected"})); n != 2 {
		t.Errorf("failed/rejected = %d", n)
	}
	if n := len(list(campaign.DeliveryFilter{Status: "pending"})); n != 1 {
		t.Errorf("pending = %d", n)
	}
	if it := list(campaign.DeliveryFilter{Channel: "sms"}); len(it) != 1 || it[0].Recipient != "+905551110001" || it[0].FinalReason != nil {
		t.Errorf("sms = %+v", it)
	}
	for _, f := range []campaign.DeliveryFilter{{Status: "bogus"}, {Channel: "push"}, {FinalReason: "nope"}, {Cursor: "x'; DROP TABLE deliveries;--"}} {
		_ = wantCode(t, mustErr(e.Svc.Deliveries(bg, c.ID, f)), campaign.CodeBadRequest)
	}
	// Another campaign's id shows nothing of this one.
	o := create(t, e, "sms")
	if p, err := e.Svc.Deliveries(bg, o.ID, campaign.DeliveryFilter{}); err != nil || len(p.Items) != 0 {
		t.Errorf("other campaign: %+v, %v", p, err)
	}
}

func TestAttempts(t *testing.T) {
	e, c := approvedWithRows(t)
	var did string
	if err := e.Pool.QueryRow(bg, `SELECT id::text FROM deliveries WHERE channel = 'sms'`).Scan(&did); err != nil {
		t.Fatal(err)
	}
	for n, outcome := range []string{"throttled", "sent"} {
		e.Exec(`INSERT INTO delivery_attempts (delivery_id, attempt_no, lease_token, started_at, finished_at, outcome, http_status, latency_ms)
		        VALUES ($1, $2, gen_random_uuid(), now(), now(), $3, $4, 12)`, did, n+1, outcome, []int{429, 202}[n])
	}
	items, err := e.Svc.Attempts(bg, c.ID, did)
	if err != nil || len(items) != 2 || items[0].AttemptNo != 1 || *items[0].Outcome != "throttled" || *items[1].HTTPStatus != 202 {
		t.Fatalf("%+v, %v", items, err)
	}
	// A delivery of another campaign, or garbage, is not found.
	o := create(t, e, "sms")
	_ = wantCode(t, mustErr(e.Svc.Attempts(bg, o.ID, did)), campaign.CodeNotFound)
	for _, bad := range []string{"x", fmt.Sprintf("%036d", 0)} {
		_ = wantCode(t, mustErr(e.Svc.Attempts(bg, c.ID, bad)), campaign.CodeNotFound)
	}
}
