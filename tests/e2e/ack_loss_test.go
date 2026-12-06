//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	dt "smartcampaigncomposer/internal/delivery/deliverytest"
)

// onlyDelivery returns the id of the campaign's single delivery.
func (s *stack) onlyDelivery(campaignID string) string {
	s.t.Helper()
	var id string
	if err := s.scc.QueryRow(context.Background(),
		`SELECT id::text FROM deliveries WHERE campaign_id = $1`, campaignID).Scan(&id); err != nil {
		s.t.Fatalf("read the delivery: %v", err)
	}
	return id
}

// checkSentOnceAfterTwoAttempts is the shared outcome of the ack-loss flows:
// two attempts, the first with the given outcome and the second a replay;
// the provider saw two requests for the key and accepted one message, whose
// id the delivery carries; the campaign is completed.
func (s *stack) checkSentOnceAfterTwoAttempts(campaignID, key, firstOutcome string) {
	s.t.Helper()
	r := dt.Get(s.t, s.scc, key)
	a := dt.Attempts(s.t, s.scc, key)
	if r.Status != "sent" || r.Attempts != 2 || r.Errors != 1 {
		s.t.Errorf("delivery: status %s, attempt_count %d, error_count %d; want sent, 2, 1", r.Status, r.Attempts, r.Errors)
	}
	if len(a) != 2 || a[0].Outcome != firstOutcome || a[1].Outcome != "replayed" {
		s.t.Errorf("attempts %+v, want [%s replayed]", a, firstOutcome)
	}

	var msgID string
	if err := s.prov.QueryRow(context.Background(),
		`SELECT provider_msg_id FROM idempotency_records WHERE idempotency_key = $1 AND outcome = 'accepted'`, key).Scan(&msgID); err != nil {
		s.t.Fatalf("provider record of %s: %v", key, err)
	}
	if r.ProviderID != msgID {
		s.t.Errorf("delivery carries provider id %q, the first acceptance is %q", r.ProviderID, msgID)
	}
	if n := count(s.t, s.prov, `SELECT count(*) FROM idempotency_records`); n != 1 {
		s.t.Errorf("provider has %d records, want 1", n)
	}
	st := s.providerStats()
	if k := st.Keys[key]; k.Requests != 2 || k.Accepted != 1 {
		s.t.Errorf("provider counters for the key: %+v, want 2 requests and 1 acceptance", k)
	}
	if got := s.stats(campaignID).Status; got != "completed" {
		s.t.Errorf("campaign status %q, want completed", got)
	}
	s.checkNoDuplicates(campaignID)
}

// ARCHITECTURE §7.8, steps 1–4: the provider accepts and commits the first
// request but answers only after 1 s; the worker times out after 300 ms and
// cannot know whether the message went out. It retries with the same key and
// gets the recorded answer back instead of a second message.
func TestAckLoss_TimedOutAcceptanceIsReplayedNotSentAgain(t *testing.T) {
	s := newStack(t, stackOptions{worker: map[string]string{"SEND_TIMEOUT": "300ms"}})
	s.seedUsers(1)
	s.addRule(`{"match":{"nth_request_for_key":1},"action":"drop_after_accept","delay":"1s"}`)
	s.startWorker()

	id, n := s.approvedCampaign("sms")
	if n != 1 {
		t.Fatalf("deliveries created: %d, want 1", n)
	}
	s.waitFinished(id, 30*time.Second)
	s.checkSentOnceAfterTwoAttempts(id, s.onlyDelivery(id), "ambiguous")
}

// ARCHITECTURE §7.8, variant A: the worker process is killed with SIGKILL
// while its request is open at the provider, after the provider has committed
// the acceptance. Nothing is written back. A second worker process takes the
// channel lock, reclaims the row when its lease has expired (the open attempt
// closes as lease_expired, D-17) and sends again with the same key, which the
// provider replays.
func TestWorkerCrash_KilledDuringAnAcceptedRequestIsReplayedByTheNextWorker(t *testing.T) {
	s := newStack(t, stackOptions{worker: map[string]string{
		"SEND_TIMEOUT":   "2s",
		"LEASE_DURATION": "3s",
	}})
	s.seedUsers(1)
	// The provider accepts, commits and then holds the answer far longer than
	// the send timeout: the worker is killed while it waits.
	s.addRule(`{"match":{"nth_request_for_key":1},"action":"drop_after_accept","delay":"30s"}`)
	first := s.startWorker()

	id, _ := s.approvedCampaign("sms")
	key := s.onlyDelivery(id)
	deadline := time.Now().Add(20 * time.Second)
	for count(t, s.prov, `SELECT count(*) FROM idempotency_records WHERE idempotency_key = $1`, key) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the provider never recorded the first request")
		}
		time.Sleep(5 * time.Millisecond)
	}
	first.kill()

	// The kill came before the worker could record anything: the row is still
	// in flight with its first attempt open.
	r := dt.Get(t, s.scc, key)
	a := dt.Attempts(t, s.scc, key)
	if r.Status != "in_flight" || len(a) != 1 || a[0].Finished {
		t.Fatalf("after the kill: status %s, attempts %+v; want in_flight with one open attempt "+
			"(the worker answered before it was killed, so this run does not test a crash)", r.Status, a)
	}

	s.startWorker()
	s.waitFinished(id, 30*time.Second)
	s.checkSentOnceAfterTwoAttempts(id, key, "lease_expired")
}

// ARCHITECTURE §7.8, variant B: 20 concurrent requests with one key and one
// payload against the running provider binary. One message is accepted, all
// 20 answers are byte-identical, and only the first answer is not a replay.
func TestConcurrentSameKey_OneAcceptanceAndIdenticalAnswers(t *testing.T) {
	s := newStack(t, stackOptions{})
	const key, n = "e2e-concurrent-key", 20
	body := `{"to":"+905550000001","body":"Merhaba","sms_encoding":"GSM7"}`

	type answer struct {
		status int
		replay string
		body   []byte
		err    error
	}
	answers := make([]answer, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			req, err := http.NewRequestWithContext(context.Background(), http.MethodPost,
				s.provider.base+"/sms/send", strings.NewReader(body))
			if err != nil {
				answers[i].err = err
				return
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Idempotency-Key", key)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				answers[i].err = err
				return
			}
			defer func() { _ = resp.Body.Close() }()
			b, err := io.ReadAll(resp.Body)
			answers[i] = answer{status: resp.StatusCode, replay: resp.Header.Get("Idempotent-Replay"), body: b, err: err}
		}()
	}
	close(start)
	wg.Wait()

	originals := 0
	for i, a := range answers {
		if a.err != nil || a.status != http.StatusOK {
			t.Fatalf("answer %d: status %d, err %v, body %s", i, a.status, a.err, a.body)
		}
		if !bytes.Equal(a.body, answers[0].body) {
			t.Errorf("answer %d differs: %s vs %s", i, a.body, answers[0].body)
		}
		if a.replay != "true" {
			originals++
		}
	}
	if originals != 1 {
		t.Errorf("%d answers were not replays, want exactly 1", originals)
	}
	if c := count(t, s.prov, `SELECT count(*) FROM idempotency_records WHERE idempotency_key = $1`, key); c != 1 {
		t.Errorf("provider has %d records for the key, want 1", c)
	}
	st := s.providerStats()
	if k := st.Keys[key]; k.Requests != n || k.Accepted != 1 {
		t.Errorf("provider counters for the key: %+v, want %d requests and 1 acceptance", k, n)
	}
	admitted := 0
	for _, v := range st.Window.AdmittedPerSecond["sms"] {
		admitted += v
	}
	if admitted != 1 {
		t.Errorf("the rate window admitted %d requests, want 1 (replays use no capacity)", admitted)
	}
}
