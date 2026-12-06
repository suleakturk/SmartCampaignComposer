//go:build integration

package campaign_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"smartcampaigncomposer/internal/campaign"
	ct "smartcampaigncomposer/internal/campaign/campaigntest"
	"smartcampaigncomposer/internal/llm"
	"smartcampaigncomposer/internal/llm/mock"
)

func approve(e *ct.Env, c campaign.Campaign) (campaign.ApproveResult, error) {
	return e.Svc.Approve(bg, c.ID, campaign.ApproveInput{SegmentVersion: c.SegmentVersion, ContentVersion: c.ContentVersion})
}

func TestApprove_WritesTheSnapshotAndStartsSending(t *testing.T) {
	e := ct.New(t)
	c := e.Ready()
	before := time.Now()
	res, err := approve(e, c)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != campaign.StatusSending || res.DeliveriesCreated != 3 || res.Replayed {
		t.Fatalf("result = %+v", res)
	}
	if a := res.Audience["sms"]; a.Matched != 4 || a.Eligible != 1 || a.NoConsent != 1 || a.MissingAddress != 1 || a.InvalidAddress != 1 {
		t.Errorf("sms audience = %+v", a)
	}
	if a := res.Audience["email"]; a.Matched != 4 || a.Eligible != 2 || a.NoConsent != 1 || a.MissingAddress != 0 || a.InvalidAddress != 1 {
		t.Errorf("email audience = %+v", a)
	}

	// Only eligible users got a row, one per user and channel.
	rows, err := e.Pool.Query(bg, `
		SELECT channel, user_id, recipient, subject, body, sms_encoding, sms_units, personalization::text,
		       payload_hash, status, attempt_count, deadline_at, next_attempt_at
		FROM deliveries WHERE campaign_id = $1 ORDER BY channel, user_id`, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	type row struct {
		channel, recipient, body, hash, status, personal string
		user                                             int64
		subject, enc                                     *string
		units                                            *int
		attempts                                         int
		deadline, next                                   time.Time
	}
	var got []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.channel, &r.user, &r.recipient, &r.subject, &r.body, &r.enc, &r.units, &r.personal, &r.hash, &r.status, &r.attempts, &r.deadline, &r.next); err != nil {
			t.Fatal(err)
		}
		got = append(got, r)
	}
	if len(got) != 3 {
		t.Fatalf("rows = %d, want 3", len(got))
	}
	em1, em2, sms := got[0], got[1], got[2]
	if em1.channel != "email" || em1.user != e.Users.Ayse || em2.user != e.Users.Zeynep || sms.channel != "sms" || sms.user != e.Users.Ayse {
		t.Fatalf("recipients = %+v", got)
	}
	if sms.recipient != "+905551110001" || sms.body != "Merhaba Ayşe, sepetin seni bekliyor." || sms.enc == nil || *sms.enc != "UCS2" || *sms.units != 36 || sms.subject != nil {
		t.Errorf("sms row = %+v", sms)
	}
	if em2.recipient != "zeynep@example.com" || *em2.subject != ct.EmailSubject || em2.body != "Merhaba Zeynep,\n\nÜrünler seni bekliyor." || em2.enc != nil || em2.units != nil {
		t.Errorf("email row = %+v", em2)
	}
	var pers map[string]string
	if err := json.Unmarshal([]byte(sms.personal), &pers); err != nil || pers["first_name"] != "Ayşe" || pers["last_name"] != "Yılmaz" || pers["city"] != "İstanbul" {
		t.Errorf("personalization = %s", sms.personal)
	}
	for _, r := range got {
		if want := campaign.PayloadHash(r.channel, r.recipient, r.subject, r.body); r.hash != want {
			t.Errorf("payload_hash of %s/%d = %s, want %s", r.channel, r.user, r.hash, want)
		}
		if r.status != "pending" || r.attempts != 0 {
			t.Errorf("row state = %s/%d", r.status, r.attempts)
		}
		if d := r.deadline.Sub(r.next); d != 30*time.Minute {
			t.Errorf("deadline - next_attempt_at = %v, want 30m", d)
		}
	}

	stored, _ := e.Svc.Get(bg, c.ID)
	if stored.Status != campaign.StatusSending || stored.ApprovedAt == nil || stored.ApprovedAt.Before(before.Add(-time.Minute)) ||
		*stored.ApprovedSegmentVersion != c.SegmentVersion || *stored.ApprovedContentVersion != c.ContentVersion ||
		stored.ApprovedContentHash == nil || len(*stored.ApprovedContentHash) != 64 || len(stored.AudienceBreakdown) == 0 {
		t.Errorf("campaign = %+v", stored)
	}
}

func TestApprove_IsIdempotent(t *testing.T) {
	e := ct.New(t)
	c := e.Ready()
	first, err := approve(e, c)
	if err != nil {
		t.Fatal(err)
	}
	again, err := approve(e, c)
	if err != nil {
		t.Fatal(err)
	}
	if !again.Replayed || again.DeliveriesCreated != first.DeliveriesCreated || again.Audience["sms"] != first.Audience["sms"] || again.Status != campaign.StatusSending {
		t.Errorf("replay = %+v, first = %+v", again, first)
	}
	if n := e.Count(`SELECT count(*) FROM deliveries WHERE campaign_id = $1`, c.ID); n != 3 {
		t.Errorf("deliveries = %d after the repeat", n)
	}
	// Different versions after approval are a conflict, not a replay.
	_, err = e.Svc.Approve(bg, c.ID, campaign.ApproveInput{SegmentVersion: c.SegmentVersion + 1, ContentVersion: c.ContentVersion})
	_ = wantCode(t, err, campaign.CodeAlreadyApproved)

	// A completed campaign answers the same way.
	e.Exec(`UPDATE campaigns SET status = 'completed', completed_at = now() WHERE id = $1`, c.ID)
	if again, err = approve(e, c); err != nil || !again.Replayed || again.Status != campaign.StatusCompleted {
		t.Errorf("completed replay = %+v, %v", again, err)
	}
}

func TestApprove_ConcurrentCallsCreateOneSnapshot(t *testing.T) {
	e := ct.New(t)
	c := e.Ready()
	const n = 8
	var wg sync.WaitGroup
	results := make([]campaign.ApproveResult, n)
	errs := make([]error, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i], errs[i] = approve(e, c)
		}()
	}
	wg.Wait()
	fresh := 0
	for i := range n {
		if errs[i] != nil {
			t.Fatalf("call %d: %v", i, errs[i])
		}
		if results[i].DeliveriesCreated != 3 {
			t.Errorf("call %d: deliveries_created = %d", i, results[i].DeliveriesCreated)
		}
		if !results[i].Replayed {
			fresh++
		}
	}
	if fresh != 1 {
		t.Errorf("%d calls did the approval, want exactly 1", fresh)
	}
	if got := e.Count(`SELECT count(*) FROM deliveries WHERE campaign_id = $1`, c.ID); got != 3 {
		t.Errorf("deliveries = %d, want 3", got)
	}
}

func TestApprove_StateAndVersionChecks(t *testing.T) {
	e := ct.New(t)
	d := create(t, e, "sms")
	_ = wantCode(t, mustErr(approve(e, d)), campaign.CodeInvalidState) // draft

	c := e.Ready()
	// The user edits the content after the preview: the old version is rejected.
	if _, err := e.Svc.PutContent(bg, c.ID, campaign.PutContentInput{
		SMSBody: "Merhaba {{first_name}}!", EmailSubject: "Konu", EmailBody: "Gövde {{first_name}}", BaseContentVersion: c.ContentVersion}); err != nil {
		t.Fatal(err)
	}
	ce := wantCode(t, mustErr(approve(e, c)), campaign.CodeVersionMismatch)
	if det, _ := ce.Details.(map[string]int); det["current_content_version"] != c.ContentVersion+1 {
		t.Errorf("details = %v", ce.Details)
	}
	if n := e.Count(`SELECT count(*) FROM deliveries`); n != 0 {
		t.Errorf("a rejected approval created %d deliveries", n)
	}
	// With the new versions it works.
	c2, _ := e.Svc.Get(bg, c.ID)
	if _, err := approve(e, c2); err != nil {
		t.Fatal(err)
	}
	// A cancelled campaign cannot be approved again.
	if _, err := e.Svc.Cancel(bg, c.ID); err != nil {
		t.Fatal(err)
	}
	_ = wantCode(t, mustErr(approve(e, c2)), campaign.CodeInvalidState)
	_ = wantCode(t, mustErr(e.Svc.Approve(bg, "not-an-id", campaign.ApproveInput{})), campaign.CodeNotFound)
}

func TestApprove_OneOverlongMessageRollsEverythingBack(t *testing.T) {
	e := ct.New(t)
	e.Exec(`UPDATE users SET first_name = $1 WHERE id = $2`, "Şükrüoğlu-Karahanlıoğlu", e.Users.Ayse) // 'ş': UCS-2, limit 70
	// 55 GSM-7 characters + the name: fine for ASCII names, 78 units with Ayşe's.
	body := strings.Repeat("a", 54) + " {{first_name}}"
	c := create(t, e, "sms", "email")
	if _, err := e.Svc.GenerateSegment(bg, c.ID); err != nil {
		t.Fatal(err)
	}
	if res, err := e.Svc.PutContent(bg, c.ID, campaign.PutContentInput{
		SMSBody: body, EmailSubject: ct.EmailSubject, EmailBody: ct.EmailBody}); err != nil || len(res.Validation) == 0 {
		t.Fatalf("the template check may only warn: %+v, %v", res, err)
	}
	c, _ = e.Svc.Get(bg, c.ID)

	_, err := approve(e, c)
	ce := wantCode(t, err, campaign.CodeRecipientLimit)
	det := ce.Details.(map[string]any)
	samples := det["samples"].([]campaign.Violation)
	if det["count"] != 1 || len(samples) != 1 || samples[0].UserID != e.Users.Ayse || samples[0].Code != "sms_too_long" || samples[0].Channel != "sms" {
		t.Errorf("details = %+v", det)
	}
	if n := e.Count(`SELECT count(*) FROM deliveries`); n != 0 {
		t.Errorf("deliveries = %d: a rejected approval must leave no queue (the e-mail rows included)", n)
	}
	stored, _ := e.Svc.Get(bg, c.ID)
	if stored.Status != campaign.StatusContentReady || stored.ApprovedAt != nil || len(stored.AudienceBreakdown) != 0 {
		t.Errorf("campaign = %+v", stored)
	}
	// Fixing the data lets the same versions through.
	e.Exec(`UPDATE users SET first_name = 'Ayşe' WHERE id = $1`, e.Users.Ayse)
	if res, err := approve(e, c); err != nil || res.DeliveriesCreated != 3 {
		t.Errorf("after the fix: %+v, %v", res, err)
	}
}

func TestApprove_MissingVariableValueIsAViolation(t *testing.T) {
	e := ct.New(t)
	e.Exec(`UPDATE users SET first_name = '  ' WHERE id = $1`, e.Users.Zeynep)
	c := e.Ready("email")
	ce := wantCode(t, mustErr(approve(e, c)), campaign.CodeRecipientLimit)
	v := ce.Details.(map[string]any)["samples"].([]campaign.Violation)[0]
	if v.Code != campaign.CodeMissingValue || v.UserID != e.Users.Zeynep || v.Channel != "email" {
		t.Errorf("violation = %+v", v)
	}
	if n := e.Count(`SELECT count(*) FROM deliveries`); n != 0 {
		t.Errorf("deliveries = %d", n)
	}
}

func TestApprove_EmptyAudience(t *testing.T) {
	e := ct.New(t)
	c := e.Ready()
	e.Exec(`UPDATE user_consents SET status = 'revoked'`)
	_ = wantCode(t, mustErr(approve(e, c)), campaign.CodeEmptyAudience)
	if n := e.Count(`SELECT count(*) FROM deliveries`); n != 0 {
		t.Errorf("deliveries = %d", n)
	}
	if stored, _ := e.Svc.Get(bg, c.ID); stored.Status != campaign.StatusContentReady {
		t.Errorf("status = %s", stored.Status)
	}
}

func TestApprove_OneChannelOnly(t *testing.T) {
	e := ct.New(t)
	c := e.Ready("email")
	res, err := approve(e, c)
	if err != nil || res.DeliveriesCreated != 2 || len(res.Audience) != 1 {
		t.Fatalf("%+v, %v", res, err)
	}
	if n := e.Count(`SELECT count(*) FROM deliveries WHERE channel = 'sms'`); n != 0 {
		t.Errorf("sms rows = %d for an e-mail campaign", n)
	}
}

func TestApprove_SnapshotSurvivesChangesToTheCustomerData(t *testing.T) {
	e := ct.New(t)
	c := e.Ready()
	if _, err := approve(e, c); err != nil {
		t.Fatal(err)
	}
	type snap struct{ recipient, body, hash string }
	read := func() map[string]snap {
		rows, err := e.Pool.Query(bg, `SELECT id::text, recipient, body, payload_hash FROM deliveries WHERE campaign_id = $1`, c.ID)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		m := map[string]snap{}
		for rows.Next() {
			var id string
			var s snap
			if err := rows.Scan(&id, &s.recipient, &s.body, &s.hash); err != nil {
				t.Fatal(err)
			}
			m[id] = s
		}
		return m
	}
	before := read()

	e.Exec(`UPDATE users SET first_name = 'Başka', phone = '+905559999999', email = 'yeni@example.com', city_code = 'ankara'`)
	e.Exec(`DELETE FROM events`)
	e.Exec(`UPDATE cities SET name = 'Yeni Ad'`)
	after := read()
	if len(after) != len(before) {
		t.Fatalf("rows %d -> %d", len(before), len(after))
	}
	for id, b := range before {
		if after[id] != b {
			t.Errorf("delivery %s changed: %+v -> %+v", id, b, after[id])
		}
	}
	// The stored audience and the replay do not follow the data either.
	res, err := approve(e, c)
	if err != nil || !res.Replayed || res.Audience["sms"].Eligible != 1 {
		t.Errorf("replay = %+v, %v", res, err)
	}
	// The definition is frozen at the database level too.
	if _, err := e.Pool.Exec(bg, `UPDATE campaigns SET sms_body = 'x' WHERE id = $1`, c.ID); err == nil {
		t.Error("the campaign trigger must refuse changes after approval")
	}
}

func TestApprove_ScalesToManyRecipientsInOneTransaction(t *testing.T) {
	e := ct.New(t)
	// 2,500 more eligible customers in Istanbul with a recent cart event.
	e.Exec(`
		INSERT INTO users (first_name, last_name, email, phone, city_code, language, created_at, updated_at)
		SELECT 'Kullanıcı' || g, 'Soyad', 'u' || g || '@example.com', '+90555' || lpad(g::text, 7, '0'), 'istanbul', 'tr', now(), now()
		FROM generate_series(1, 2500) g`)
	e.Exec(`INSERT INTO user_consents SELECT id, 'sms', 'granted', now() FROM users WHERE email LIKE 'u%@example.com'`)
	e.Exec(`INSERT INTO user_consents SELECT id, 'email', 'granted', now() FROM users WHERE email LIKE 'u%@example.com'`)
	e.Exec(`INSERT INTO events (user_id, type, occurred_at) SELECT id, 'cart_add', now() - interval '3 days' FROM users WHERE email LIKE 'u%@example.com'`)
	c := e.Ready()
	res, err := approve(e, c)
	if err != nil {
		t.Fatal(err)
	}
	if res.DeliveriesCreated != 2501+2502 { // 1 SMS and 2 e-mails from the base data, plus 2,500 each
		t.Errorf("deliveries_created = %d, want 5003", res.DeliveriesCreated)
	}
	if n := e.Count(`SELECT count(*) FROM deliveries WHERE campaign_id = $1`, c.ID); n != res.DeliveriesCreated {
		t.Errorf("rows = %d", n)
	}
	if n := e.Count(`SELECT count(DISTINCT (user_id, channel)) FROM deliveries WHERE campaign_id = $1`, c.ID); n != res.DeliveriesCreated {
		t.Errorf("duplicate (user, channel) rows: %d distinct", n)
	}
}

// ── cancel ───────────────────────────────────────────────────────────────────

func TestCancel(t *testing.T) {
	e := ct.New(t)
	d := create(t, e, "sms")
	_ = wantCode(t, mustErr(e.Svc.Cancel(bg, d.ID)), campaign.CodeInvalidState)

	c := e.Ready()
	if _, err := approve(e, c); err != nil {
		t.Fatal(err)
	}
	// One delivery is already on the wire.
	e.Exec(`UPDATE deliveries SET status = 'in_flight', attempt_count = 1, lease_token = gen_random_uuid(),
	        locked_by = 'w', locked_until = now() + interval '30 seconds'
	        WHERE id = (SELECT id FROM deliveries WHERE channel = 'sms')`)
	got, err := e.Svc.Cancel(bg, c.ID)
	if err != nil || got.Status != campaign.StatusCancelled || got.CancelledAt == nil {
		t.Fatalf("%+v, %v", got, err)
	}
	if n := e.Count(`SELECT count(*) FROM deliveries WHERE status = 'cancelled' AND final_reason = 'campaign_cancelled'`); n != 2 {
		t.Errorf("cancelled deliveries = %d, want 2 (the in-flight one is left to its result)", n)
	}
	if n := e.Count(`SELECT count(*) FROM deliveries WHERE status = 'in_flight'`); n != 1 {
		t.Errorf("in_flight = %d", n)
	}
	// Cancelling again is a no-op.
	if again, err := e.Svc.Cancel(bg, c.ID); err != nil || again.Status != campaign.StatusCancelled {
		t.Errorf("second cancel: %+v, %v", again, err)
	}
	// A completed campaign cannot be cancelled.
	e2 := ct.New(t)
	c2 := e2.Ready()
	if _, err := approve(e2, c2); err != nil {
		t.Fatal(err)
	}
	e2.Exec(`UPDATE campaigns SET status = 'completed', completed_at = now() WHERE id = $1`, c2.ID)
	_ = wantCode(t, mustErr(e2.Svc.Cancel(bg, c2.ID)), campaign.CodeInvalidState)
}

// ── a model that disappears mid-stream must not leave a half-saved campaign ──

func TestGenerateContent_ModelErrorLeavesTheCampaignUntouched(t *testing.T) {
	e := ct.New(t, mock.WithScenario(func(n int, t llm.Turn) (json.RawMessage, error) {
		if t.Kind == llm.KindSegment {
			return ct.Scenario(n, t)
		}
		return nil, llm.ErrStream
	}))
	c := create(t, e, "sms")
	if _, err := e.Svc.GenerateSegment(context.Background(), c.ID); err != nil {
		t.Fatal(err)
	}
	_ = wantCode(t, mustErr(e.Svc.GenerateContent(bg, c.ID, nil)), campaign.CodeLLMFailed)
	stored, _ := e.Svc.Get(bg, c.ID)
	if stored.ContentVersion != 0 || stored.Status != campaign.StatusSegmentReady {
		t.Errorf("stored = %+v", stored)
	}
	if n := e.Count(`SELECT count(*) FROM llm_calls WHERE kind = 'content' AND outcome = 'error'`); n != 1 {
		t.Errorf("the failed call must be recorded, got %d", n)
	}
}

// TestApprove_LocksTheCampaignBeforeDoingAnyWork pins where approval waits
// for a concurrent writer of the campaign row: at its first statement (the
// FOR UPDATE load), before rendering or writing a single delivery. Without
// the row lock, approval would still be correct (REPEATABLE READ plus the
// 40001 retry), but it would render the whole audience first and block only
// when it writes: at the deliveries INSERT (its foreign key check takes a key
// share lock on the campaign row) or at the final UPDATE, by then holding a
// write lock on deliveries. This test fails in that case (mutation-checked).
func TestApprove_LocksTheCampaignBeforeDoingAnyWork(t *testing.T) {
	e := ct.New(t)
	c := e.Ready()

	// Hold the campaign's row lock from another transaction.
	holder, err := e.Pool.Begin(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Rollback(bg) }()
	var holderPID int
	if err := holder.QueryRow(bg, `SELECT pg_backend_pid()`).Scan(&holderPID); err != nil {
		t.Fatal(err)
	}
	if _, err := holder.Exec(bg, `SELECT 1 FROM campaigns WHERE id = $1 FOR UPDATE`, c.ID); err != nil {
		t.Fatal(err)
	}

	type outcome struct {
		res campaign.ApproveResult
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		res, err := approve(e, c)
		done <- outcome{res, err}
	}()

	// Wait until the approval's backend is blocked by the holder.
	var blockedPID int
	var query string
	deadline := time.Now().Add(10 * time.Second)
	for {
		err := e.Pool.QueryRow(bg, `
			SELECT pid, query FROM pg_stat_activity
			WHERE datname = current_database() AND $1 = ANY(pg_blocking_pids(pid))`, holderPID).Scan(&blockedPID, &query)
		if err == nil {
			break
		}
		select {
		case o := <-done:
			t.Fatalf("approval finished without waiting for the row lock: %+v, %v", o.res, o.err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("approval never blocked on the campaign row")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Blocked at the start: no write lock on deliveries, i.e. nothing inserted.
	if n := e.Count(`
		SELECT count(*) FROM pg_locks
		WHERE pid = $1 AND relation = 'deliveries'::regclass AND mode = 'RowExclusiveLock'`, blockedPID); n != 0 {
		t.Errorf("approval reached the deliveries write before waiting (blocked on %q)", strings.TrimSpace(query))
	}
	if !strings.Contains(query, "FOR UPDATE") {
		t.Errorf("approval is blocked on %q, want the FOR UPDATE load", strings.TrimSpace(query))
	}

	// Release: the approval goes through as a fresh one.
	if err := holder.Commit(bg); err != nil {
		t.Fatal(err)
	}
	select {
	case o := <-done:
		if o.err != nil || o.res.Replayed || o.res.DeliveriesCreated != 3 {
			t.Fatalf("after release: %+v, %v", o.res, o.err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("approval did not finish after the lock was released")
	}
}
