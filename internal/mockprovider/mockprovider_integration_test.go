//go:build integration

package mockprovider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"smartcampaigncomposer/internal/config"
	"smartcampaigncomposer/internal/store"
	"smartcampaigncomposer/internal/testutil/pgtest"
)

// ── harness ──────────────────────────────────────────────────────────────────

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

type harness struct {
	t      *testing.T
	url    string
	pool   *pgxpool.Pool
	client *http.Client
}

type reply struct {
	Status int
	Header http.Header
	Body   string
}

// newHarness starts the provider on a real HTTP server backed by its own
// freshly migrated PostgreSQL database.
func newHarness(t *testing.T, mutate func(*config.MockProvider), now func() time.Time) *harness {
	t.Helper()
	return newHarnessOn(t, pgtest.NewPool(t, pgtest.NewDatabase(t, store.DatabaseProvider)), mutate, now)
}

// newHarnessOn starts a provider on an existing database, so two of them can
// stand in for two provider processes sharing one database.
func newHarnessOn(t *testing.T, pool *pgxpool.Pool, mutate func(*config.MockProvider), now func() time.Time) *harness {
	t.Helper()
	cfg := config.MockProvider{RateLimit: 100000, RetryAfter: time.Second, Admin: true, ChaosSeed: 1}
	if mutate != nil {
		mutate(&cfg)
	}
	mux := http.NewServeMux()
	New(Options{Pool: pool, Config: cfg, Now: now}).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &harness{
		t: t, url: srv.URL, pool: pool,
		// No keep-alive: Go's transport silently re-sends requests that carry an
		// Idempotency-Key when a reused connection dies, which would hide the
		// dropped responses these tests exist to observe.
		client: &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}},
	}
}

func (h *harness) do(method, path, key, body string, client *http.Client) (reply, error) {
	h.t.Helper()
	if client == nil {
		client = h.client
	}
	req, err := http.NewRequestWithContext(context.Background(), method, h.url+path, strings.NewReader(body))
	if err != nil {
		h.t.Fatal(err)
	}
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return reply{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return reply{}, err
	}
	return reply{resp.StatusCode, resp.Header, string(b)}, nil
}

func (h *harness) post(path, key, body string) reply {
	h.t.Helper()
	r, err := h.do(http.MethodPost, path, key, body, nil)
	if err != nil {
		h.t.Fatalf("POST %s (key %q): %v", path, key, err)
	}
	return r
}

func (h *harness) get(path string) reply {
	h.t.Helper()
	r, err := h.do(http.MethodGet, path, "", "", nil)
	if err != nil {
		h.t.Fatalf("GET %s: %v", path, err)
	}
	return r
}

func (h *harness) addRule(rule string) {
	h.t.Helper()
	if r := h.post("/admin/chaos/rules", "", rule); r.Status != http.StatusCreated {
		h.t.Fatalf("add rule %s: %d %s", rule, r.Status, r.Body)
	}
}

func (h *harness) records(outcome string) int {
	h.t.Helper()
	var n int
	err := h.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM idempotency_records WHERE $1 = '' OR outcome = $1`, outcome).Scan(&n)
	if err != nil {
		h.t.Fatal(err)
	}
	return n
}

func sms(to string) string {
	return fmt.Sprintf(`{"to":%q,"body":"Merhaba","sms_encoding":"GSM7"}`, to)
}

func smsBody(to, body string) string {
	return fmt.Sprintf(`{"to":%q,"body":%q,"sms_encoding":"GSM7"}`, to, body)
}

const email = `{"to":"ayse@example.com","subject":"Selam","body":"Merhaba"}`

func decode(t *testing.T, body string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatalf("response is not JSON: %q", body)
	}
	return m
}

func errCode(t *testing.T, body string) string {
	t.Helper()
	e, _ := decode(t, body)["error"].(map[string]any)
	code, _ := e["code"].(string)
	return code
}

func messageID(t *testing.T, body string) string {
	t.Helper()
	id, _ := decode(t, body)["provider_message_id"].(string)
	if id == "" {
		t.Fatalf("no provider_message_id in %q", body)
	}
	return id
}

// ── idempotency and payload hash ─────────────────────────────────────────────

func TestSend_AcceptsAndReplaysByteForByte(t *testing.T) {
	h := newHarness(t, nil, nil)

	first := h.post("/sms/send", "K1", sms("+905551234567"))
	if first.Status != 200 {
		t.Fatalf("first: %d %s", first.Status, first.Body)
	}
	if first.Header.Get("Idempotent-Replay") != "" {
		t.Error("the first response is not a replay")
	}
	id := messageID(t, first.Body)
	if got := decode(t, first.Body); got["status"] != "accepted" || got["channel"] != "sms" {
		t.Errorf("unexpected body %s", first.Body)
	}

	for i := 0; i < 3; i++ {
		again := h.post("/sms/send", "K1", sms("+905551234567"))
		if again.Status != first.Status || again.Body != first.Body {
			t.Fatalf("replay %d differs:\n first:  %d %s\n replay: %d %s", i, first.Status, first.Body, again.Status, again.Body)
		}
		if again.Header.Get("Idempotent-Replay") != "true" {
			t.Error("replay must carry Idempotent-Replay: true")
		}
		if messageID(t, again.Body) != id {
			t.Error("replay must return the first provider_message_id")
		}
	}
	if n := h.records(""); n != 1 {
		t.Errorf("records = %d, want 1", n)
	}
}

func TestSend_ReplayIgnoresJSONOrderAndWhitespace(t *testing.T) {
	h := newHarness(t, nil, nil)
	first := h.post("/sms/send", "K1", `{"to":"+905551234567","body":"Merhaba","sms_encoding":"GSM7"}`)
	reordered := h.post("/sms/send", "K1", "{\n \"sms_encoding\": \"GSM7\",\n \"body\": \"Merhaba\",\n \"to\": \"+905551234567\"\n}")
	if reordered.Status != 200 || reordered.Body != first.Body || reordered.Header.Get("Idempotent-Replay") != "true" {
		t.Errorf("reordered payload must replay: %d %s", reordered.Status, reordered.Body)
	}
}

func TestSend_ClientSuppliedHashHeaderIsIgnored(t *testing.T) {
	h := newHarness(t, nil, nil)
	// The provider computes the hash itself: a lying header changes nothing.
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, h.url+"/sms/send", strings.NewReader(sms("+905551234567")))
	req.Header.Set("Idempotency-Key", "K1")
	req.Header.Set("X-Payload-Hash", "deadbeef")
	resp, err := h.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if r := h.post("/sms/send", "K1", sms("+905551234567")); r.Status != 200 || r.Header.Get("Idempotent-Replay") != "true" {
		t.Errorf("same payload without the header must replay: %d", r.Status)
	}
}

func TestSend_SameKeyDifferentPayloadIs422AndRecordsNothing(t *testing.T) {
	h := newHarness(t, nil, nil)
	first := h.post("/sms/send", "K1", smsBody("+905551234567", "A"))

	for name, tc := range map[string]struct{ path, body string }{
		"other body":      {"/sms/send", smsBody("+905551234567", "B")},
		"other recipient": {"/sms/send", smsBody("+905559999999", "A")},
		"other channel":   {"/email/send", email},
	} {
		r := h.post(tc.path, "K1", tc.body)
		if r.Status != 422 || errCode(t, r.Body) != CodeKeyReused {
			t.Errorf("%s: %d %s, want 422 %s", name, r.Status, r.Body, CodeKeyReused)
		}
		if r.Header.Get("Idempotent-Replay") != "" {
			t.Errorf("%s: a 422 is not a replay", name)
		}
	}
	if n := h.records(""); n != 1 {
		t.Errorf("records = %d, want 1 (422 must not create or change a record)", n)
	}
	if again := h.post("/sms/send", "K1", smsBody("+905551234567", "A")); again.Body != first.Body || again.Status != 200 {
		t.Error("the original record must be unaffected by the 422s")
	}
}

func TestSend_ConcurrentSameKeyAcceptsExactlyOnce(t *testing.T) {
	h := newHarness(t, func(c *config.MockProvider) { c.RateLimit = 5 }, nil)
	const n = 20

	var wg sync.WaitGroup
	start := make(chan struct{})
	replies := make([]reply, n)
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			replies[i], errs[i] = h.do(http.MethodPost, "/sms/send", "SAME", sms("+905551234567"), nil)
		}()
	}
	close(start)
	wg.Wait()

	fresh := 0
	for i, r := range replies {
		if errs[i] != nil {
			t.Fatalf("request %d: %v", i, errs[i])
		}
		if r.Status != 200 {
			t.Fatalf("request %d: %d %s", i, r.Status, r.Body)
		}
		if r.Body != replies[0].Body {
			t.Errorf("request %d body differs from request 0", i)
		}
		if r.Header.Get("Idempotent-Replay") == "" {
			fresh++
		}
	}
	if fresh != 1 {
		t.Errorf("%d responses claim to be the original, want exactly 1", fresh)
	}
	if got := h.records("accepted"); got != 1 {
		t.Errorf("accepted records = %d, want 1", got)
	}
	if msgs := h.get("/admin/messages"); strings.Count(msgs.Body, `"provider_message_id"`) != 1 {
		t.Errorf("messages: %s", msgs.Body)
	}

	// Duplicates are not new sends: they must not leave admissions in the
	// window (limit 5 here), whether they lost the insert race or hit the record.
	var st struct {
		Window struct {
			Admitted map[string]map[string]int `json:"admitted_per_second"`
		} `json:"window"`
		Totals struct{ Accepted, Replays int }
	}
	_ = json.Unmarshal([]byte(h.get("/admin/stats").Body), &st)
	admitted := 0
	for _, n := range st.Window.Admitted["sms"] {
		admitted += n
	}
	if admitted != 1 {
		t.Errorf("window holds %d admissions after 20 duplicates, want 1", admitted)
	}
	for i := 0; i < 4; i++ {
		if r := h.post("/sms/send", fmt.Sprintf("OTHER-%d", i), sms("+905551234567")); r.Status != 200 {
			t.Errorf("other key %d: %d (window capacity must still be 4)", i, r.Status)
		}
	}
}

func TestSend_TwoProcessesRaceOnOneKeyAndTheLoserGivesItsSlotBack(t *testing.T) {
	// Two servers on one database stand in for two provider processes: they
	// share no key lock, so the database unique index alone arbitrates.
	limit := func(c *config.MockProvider) { c.RateLimit = 1000 }
	a := newHarness(t, limit, nil)
	b := newHarnessOn(t, a.pool, limit, nil)

	const n = 40
	var wg sync.WaitGroup
	start := make(chan struct{})
	replies := make([]reply, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			h := a
			if i%2 == 1 {
				h = b
			}
			replies[i] = h.post("/sms/send", "SHARED", sms("+905551234567"))
		}()
	}
	close(start)
	wg.Wait()

	fresh := 0
	for i, r := range replies {
		if r.Status != 200 || r.Body != replies[0].Body {
			t.Fatalf("request %d: %d %s", i, r.Status, r.Body)
		}
		if r.Header.Get("Idempotent-Replay") == "" {
			fresh++
		}
	}
	if fresh != 1 || a.records("accepted") != 1 {
		t.Errorf("fresh responses = %d, accepted records = %d, want 1 and 1", fresh, a.records("accepted"))
	}

	admitted := 0
	for _, h := range []*harness{a, b} {
		var st struct {
			Window struct {
				Admitted map[string]map[string]int `json:"admitted_per_second"`
			}
		}
		_ = json.Unmarshal([]byte(h.get("/admin/stats").Body), &st)
		for _, n := range st.Window.Admitted["sms"] {
			admitted += n
		}
	}
	if admitted != 1 {
		t.Errorf("windows hold %d admissions for one accepted message, want 1 (losers must release)", admitted)
	}
}

func TestSend_SameKeyDifferentPayloadConcurrentlyAcceptsOne(t *testing.T) {
	h := newHarness(t, nil, nil)
	var wg sync.WaitGroup
	var mu sync.Mutex
	statuses := map[int]int{}
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := h.post("/sms/send", "RACE", smsBody("+905551234567", fmt.Sprint("variant ", i%2)))
			mu.Lock()
			statuses[r.Status]++
			mu.Unlock()
		}()
	}
	wg.Wait()
	if h.records("accepted") != 1 {
		t.Errorf("accepted = %d, want 1", h.records("accepted"))
	}
	if statuses[200] == 0 || statuses[422] == 0 || statuses[200]+statuses[422] != 10 {
		t.Errorf("statuses %v: the losing payload must get 422 and the winning one 200", statuses)
	}
}

func TestSend_EmailChannel(t *testing.T) {
	h := newHarness(t, nil, nil)
	r := h.post("/email/send", "E1", email)
	if r.Status != 200 || decode(t, r.Body)["channel"] != "email" {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
}

// ── malformed and rejected payloads ──────────────────────────────────────────

func TestSend_MalformedRequestsAreNotRecorded(t *testing.T) {
	h := newHarness(t, nil, nil)
	tests := []struct {
		name, key, body, code string
	}{
		{"no key", "", sms("+905551234567"), CodeMissingKey},
		{"key too long", strings.Repeat("k", 256), sms("+905551234567"), CodeMissingKey},
		{"not json", "K", "hello", CodeInvalidRequest},
		{"unknown field", "K", `{"to":"+905551234567","body":"x","sms_encoding":"GSM7","x":1}`, CodeInvalidRequest},
		{"missing encoding", "K", `{"to":"+905551234567","body":"x"}`, CodeInvalidRequest},
	}
	for _, tt := range tests {
		r := h.post("/sms/send", tt.key, tt.body)
		if r.Status != 400 || errCode(t, r.Body) != tt.code {
			t.Errorf("%s: %d %s, want 400 %s", tt.name, r.Status, r.Body, tt.code)
		}
	}
	if n := h.records(""); n != 0 {
		t.Errorf("records = %d, malformed requests must not be recorded", n)
	}
	// The key is still free afterwards.
	if r := h.post("/sms/send", "K", sms("+905551234567")); r.Status != 200 {
		t.Errorf("key used by malformed requests must remain usable, got %d", r.Status)
	}
}

func TestSend_PermanentPayloadRejectionIsRecordedAndReplayed(t *testing.T) {
	h := newHarness(t, nil, nil)
	first := h.post("/sms/send", "BAD", sms("12345"))
	if first.Status != 400 || errCode(t, first.Body) != CodeInvalidRecipient {
		t.Fatalf("%d %s", first.Status, first.Body)
	}
	if h.records("rejected") != 1 || h.records("accepted") != 0 {
		t.Fatal("expected exactly one rejected record")
	}
	var id *string
	if err := h.pool.QueryRow(context.Background(), `SELECT provider_msg_id FROM idempotency_records WHERE idempotency_key = 'BAD'`).Scan(&id); err != nil || id != nil {
		t.Errorf("a rejection has no provider message id (id=%v err=%v)", id, err)
	}

	again := h.post("/sms/send", "BAD", sms("12345"))
	if again.Status != 400 || again.Body != first.Body || again.Header.Get("Idempotent-Replay") != "true" {
		t.Errorf("rejection must replay: %d %s", again.Status, again.Body)
	}
	if r := h.post("/sms/send", "BAD", sms("+905551234567")); r.Status != 422 {
		t.Errorf("a corrected payload under the same key is a different payload: %d", r.Status)
	}
	if msgs := h.get("/admin/messages"); strings.Contains(msgs.Body, "BAD") {
		t.Error("rejected messages are not delivered messages")
	}
}

// ── transient failures are not recorded ──────────────────────────────────────

func TestSend_TransientFailuresAreNotRecordedAndRetrySucceeds(t *testing.T) {
	h := newHarness(t, nil, nil)
	h.addRule(`{"match":{"idempotency_key":"K","nth_request_for_key":1},"action":"error_5xx","status":502}`)
	h.addRule(`{"match":{"idempotency_key":"K","nth_request_for_key":2},"action":"throttle_429"}`)

	r1 := h.post("/sms/send", "K", sms("+905551234567"))
	if r1.Status != 502 || errCode(t, r1.Body) != CodeUnavailable {
		t.Fatalf("first: %d %s", r1.Status, r1.Body)
	}
	if h.records("") != 0 {
		t.Fatal("a 5xx must not be recorded")
	}

	r2 := h.post("/sms/send", "K", sms("+905551234567"))
	if r2.Status != 429 || r2.Header.Get("Retry-After") != "1" || errCode(t, r2.Body) != CodeRateLimited {
		t.Fatalf("second: %d %v %s", r2.Status, r2.Header, r2.Body)
	}
	if h.records("") != 0 {
		t.Fatal("a 429 must not be recorded")
	}

	r3 := h.post("/sms/send", "K", sms("+905551234567"))
	if r3.Status != 200 || r3.Header.Get("Idempotent-Replay") != "" {
		t.Fatalf("third: %d %s (a retry after transient failures is a first acceptance)", r3.Status, r3.Body)
	}
	if h.records("accepted") != 1 {
		t.Errorf("accepted = %d", h.records("accepted"))
	}
	r4 := h.post("/sms/send", "K", sms("+905551234567"))
	if r4.Body != r3.Body || r4.Header.Get("Idempotent-Replay") != "true" {
		t.Error("after the success the key replays")
	}
}

func TestSend_ChaosPermanentRejectionIsRecorded(t *testing.T) {
	h := newHarness(t, nil, nil)
	h.addRule(`{"match":{"nth_request_for_key":1},"action":"reject_permanent"}`)

	r1 := h.post("/sms/send", "K", sms("+905551234567"))
	if r1.Status != 400 || errCode(t, r1.Body) != CodeRejected {
		t.Fatalf("%d %s", r1.Status, r1.Body)
	}
	r2 := h.post("/sms/send", "K", sms("+905551234567"))
	if r2.Status != 400 || r2.Body != r1.Body || r2.Header.Get("Idempotent-Replay") != "true" {
		t.Errorf("permanent rejection must replay: %d %s", r2.Status, r2.Body)
	}
	if h.records("rejected") != 1 || h.records("accepted") != 0 {
		t.Error("expected one rejected record and nothing accepted")
	}
}

// ── accept, then lose the response ───────────────────────────────────────────

func TestSend_DropAfterAcceptCommitsThenCutsTheConnection(t *testing.T) {
	h := newHarness(t, nil, nil)
	h.addRule(`{"match":{"idempotency_key":"K","nth_request_for_key":1},"action":"drop_after_accept"}`)

	if r, err := h.do(http.MethodPost, "/sms/send", "K", sms("+905551234567"), nil); err == nil {
		t.Fatalf("the client must not receive a response, got %d %s", r.Status, r.Body)
	}
	// The caller saw nothing, yet the acceptance is committed.
	if h.records("accepted") != 1 {
		t.Fatalf("accepted = %d, want 1 (commit happens before the drop)", h.records("accepted"))
	}

	again := h.post("/sms/send", "K", sms("+905551234567"))
	if again.Status != 200 || again.Header.Get("Idempotent-Replay") != "true" {
		t.Fatalf("retry: %d %v", again.Status, again.Header)
	}
	var msgs struct {
		Messages []struct {
			Key string `json:"idempotency_key"`
			ID  string `json:"provider_message_id"`
		}
	}
	if err := json.Unmarshal([]byte(h.get("/admin/messages").Body), &msgs); err != nil || len(msgs.Messages) != 1 {
		t.Fatalf("messages: %v %+v", err, msgs)
	}
	if msgs.Messages[0].ID != messageID(t, again.Body) {
		t.Error("the replay must carry the id of the first, unseen acceptance")
	}

	var st struct {
		Keys   map[string]keyCount `json:"keys"`
		Totals stats               `json:"totals"`
	}
	_ = json.Unmarshal([]byte(h.get("/admin/stats").Body), &st)
	if k := st.Keys["K"]; k.Requests != 2 || k.Accepted != 1 {
		t.Errorf("key counters %+v, want 2 requests and 1 acceptance", k)
	}
	if st.Totals.DropAfterAccept != 1 {
		t.Errorf("drop counter = %d", st.Totals.DropAfterAccept)
	}
}

func TestSend_DropAfterAcceptDelayLetsTheClientTimeOut(t *testing.T) {
	h := newHarness(t, nil, nil)
	h.addRule(`{"match":{"nth_request_for_key":1},"action":"drop_after_accept","delay":"600ms"}`)

	short := &http.Client{Timeout: 150 * time.Millisecond, Transport: &http.Transport{DisableKeepAlives: true}}
	start := time.Now()
	_, err := h.do(http.MethodPost, "/sms/send", "K", sms("+905551234567"), short)
	if err == nil {
		t.Fatal("expected a client timeout")
	}
	if time.Since(start) > 500*time.Millisecond {
		t.Errorf("client waited %v", time.Since(start))
	}
	if h.records("accepted") != 1 {
		t.Error("the acceptance must be committed before the delay starts")
	}
	if r := h.post("/sms/send", "K", sms("+905551234567")); r.Header.Get("Idempotent-Replay") != "true" {
		t.Error("the retry must replay the unseen acceptance")
	}
}

// ── sliding window ───────────────────────────────────────────────────────────

func TestSend_SlidingWindowAndRetryAfter(t *testing.T) {
	clock := &fakeClock{t: time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)}
	h := newHarness(t, func(c *config.MockProvider) {
		c.RateLimit = 3
		c.RetryAfter = 1500 * time.Millisecond // header carries whole seconds, rounded up
	}, clock.Now)

	for i := 0; i < 3; i++ {
		if r := h.post("/sms/send", fmt.Sprint("k", i), sms("+905551234567")); r.Status != 200 {
			t.Fatalf("request %d within the limit: %d", i, r.Status)
		}
	}

	r := h.post("/sms/send", "k3", sms("+905551234567"))
	if r.Status != 429 || r.Header.Get("Retry-After") != "2" || errCode(t, r.Body) != CodeRateLimited {
		t.Fatalf("over the limit: %d %v %s", r.Status, r.Header, r.Body)
	}
	if h.records("") != 3 {
		t.Error("a window rejection must not be recorded")
	}

	// A different channel has its own window.
	if r := h.post("/email/send", "e0", email); r.Status != 200 {
		t.Errorf("email must not share the sms window: %d", r.Status)
	}

	// Replaying an accepted request is not a new send, even with a full window.
	if r := h.post("/sms/send", "k0", sms("+905551234567")); r.Status != 200 || r.Header.Get("Idempotent-Replay") != "true" {
		t.Errorf("replay against a full window: %d", r.Status)
	}
	// But a different payload under an accepted key is answered (422), not throttled.
	if r := h.post("/sms/send", "k0", smsBody("+905551234567", "other")); r.Status != 422 {
		t.Errorf("key reuse against a full window: %d", r.Status)
	}

	clock.Advance(999 * time.Millisecond)
	if r := h.post("/sms/send", "k3", sms("+905551234567")); r.Status != 429 {
		t.Errorf("999ms later the window is still full: %d", r.Status)
	}
	clock.Advance(time.Millisecond)
	if r := h.post("/sms/send", "k3", sms("+905551234567")); r.Status != 200 || r.Header.Get("Idempotent-Replay") != "" {
		t.Errorf("1s later the same key is accepted as a fresh send: %d", r.Status)
	}
	if h.records("accepted") != 5 { // k0..k2, e0, k3
		t.Errorf("accepted = %d, want 5", h.records("accepted"))
	}
}

func TestSend_NoSecondExceedsTheLimitUnderLoad(t *testing.T) {
	h := newHarness(t, func(c *config.MockProvider) { c.RateLimit = 20 }, nil)
	var wg sync.WaitGroup
	sem := make(chan struct{}, 16)
	for i := 0; i < 200; i++ {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			_, _ = h.do(http.MethodPost, "/sms/send", fmt.Sprint("load-", i), sms("+905551234567"), nil)
		}()
	}
	wg.Wait()

	var st struct {
		Window struct {
			Peak map[string]int `json:"max_admitted_in_second"`
		}
		Totals stats
	}
	_ = json.Unmarshal([]byte(h.get("/admin/stats").Body), &st)
	if st.Window.Peak["sms"] > 20 {
		t.Errorf("peak admitted in one second = %d > 20", st.Window.Peak["sms"])
	}
	if st.Totals.WindowThrottled == 0 {
		t.Error("200 requests against a limit of 20 must have been throttled at least once")
	}
}

// ── chaos repeatability ──────────────────────────────────────────────────────

// chaosSequences sends every key until it reaches a terminal answer and
// returns what each attempt looked like.
func chaosSequences(t *testing.T, seed int64, keys int, concurrent bool) map[string]string {
	t.Helper()
	h := newHarness(t, func(c *config.MockProvider) {
		c.ChaosSeed = seed
		c.Chaos5xxRate, c.Chaos429Rate, c.ChaosPermanentRate, c.ChaosDropAfterAcceptRate = 0.2, 0.1, 0.15, 0.15
	}, nil)

	one := func(key string) string {
		var seq []string
		for attempt := 0; attempt < 30; attempt++ {
			r, err := h.do(http.MethodPost, "/sms/send", key, sms("+905551234567"), nil)
			switch {
			case err != nil:
				seq = append(seq, "dropped")
			case r.Header.Get("Idempotent-Replay") == "true":
				seq = append(seq, fmt.Sprint("replay-", r.Status))
				return strings.Join(seq, ",")
			case r.Status == 200 || r.Status == 400:
				seq = append(seq, fmt.Sprint("final-", r.Status))
				return strings.Join(seq, ",")
			default:
				seq = append(seq, fmt.Sprint("transient-", r.Status))
			}
		}
		t.Fatalf("key %s never reached a terminal answer: %v", key, seq)
		return ""
	}

	out := make(map[string]string, keys)
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 12)
	for i := 0; i < keys; i++ {
		key := fmt.Sprint("chaos-", i)
		run := func() {
			s := one(key)
			mu.Lock()
			out[key] = s
			mu.Unlock()
		}
		if concurrent {
			wg.Add(1)
			sem <- struct{}{}
			go func() {
				defer wg.Done()
				defer func() { <-sem }()
				run()
			}()
		} else {
			run()
		}
	}
	wg.Wait()
	return out
}

func TestChaos_SameSeedReproducesTheSameSequencesEvenConcurrently(t *testing.T) {
	const keys = 120
	a := chaosSequences(t, 11, keys, false)
	b := chaosSequences(t, 11, keys, false)
	c := chaosSequences(t, 11, keys, true)
	other := chaosSequences(t, 12, keys, false)

	diff := func(x, y map[string]string) int {
		n := 0
		for k, v := range x {
			if y[k] != v {
				n++
			}
		}
		return n
	}
	if n := diff(a, b); n != 0 {
		t.Errorf("two sequential runs with the same seed differ on %d keys", n)
	}
	if n := diff(a, c); n != 0 {
		t.Errorf("a concurrent run differs from the sequential one on %d keys", n)
	}
	if diff(a, other) == 0 {
		t.Error("a different seed must change at least some sequences")
	}

	// The scenario must actually exercise every kind of chaos, or the
	// comparison above proves little.
	all := strings.Join(mapValues(a), "|")
	for _, want := range []string{"transient-503", "transient-429", "dropped", "replay-200", "final-400", "final-200"} {
		if !strings.Contains(all, want) {
			t.Errorf("scenario never produced %q", want)
		}
	}
}

func mapValues(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

// ── admin ────────────────────────────────────────────────────────────────────

func TestAdmin_DisabledAnswers404WhileSendingKeepsWorking(t *testing.T) {
	h := newHarness(t, func(c *config.MockProvider) { c.Admin = false }, nil)
	for _, ep := range []struct{ method, path string }{
		{http.MethodGet, "/admin/messages"},
		{http.MethodGet, "/admin/stats"},
		{http.MethodPost, "/admin/chaos/rules"},
		{http.MethodPost, "/admin/reset"},
		{http.MethodGet, "/admin/reset"},
		{http.MethodGet, "/admin/"},
		{http.MethodDelete, "/admin/stats"},
	} {
		r, err := h.do(ep.method, ep.path, "", `{"action":"throttle_429"}`, nil)
		if err != nil || r.Status != 404 {
			t.Errorf("%s %s: %+v %v, want 404", ep.method, ep.path, r, err)
		}
	}
	if r := h.post("/sms/send", "K", sms("+905551234567")); r.Status != 200 {
		t.Errorf("sending must work without admin: %d", r.Status)
	}
	if h.records("") != 1 {
		t.Error("a disabled reset must not have touched the data")
	}
}

func TestAdmin_EnabledMessagesStatsRulesAndReset(t *testing.T) {
	h := newHarness(t, nil, nil)
	h.post("/sms/send", "S1", sms("+905551234567"))
	h.post("/sms/send", "S2", sms("+905551234568"))
	h.post("/email/send", "E1", email)
	h.post("/sms/send", "BAD", sms("nope")) // rejected: not a delivered message

	type msgs struct {
		Messages []struct {
			Key     string `json:"idempotency_key"`
			Channel string `json:"channel"`
			To      string `json:"to"`
		}
	}
	var all, onlySMS msgs
	_ = json.Unmarshal([]byte(h.get("/admin/messages").Body), &all)
	_ = json.Unmarshal([]byte(h.get("/admin/messages?channel=sms").Body), &onlySMS)
	if len(all.Messages) != 3 || len(onlySMS.Messages) != 2 {
		t.Errorf("messages: all=%d sms=%d, want 3 and 2", len(all.Messages), len(onlySMS.Messages))
	}
	for _, q := range []string{"?channel=fax", "?limit=0", "?limit=x"} {
		if r := h.get("/admin/messages" + q); r.Status != 400 {
			t.Errorf("messages%s: %d, want 400", q, r.Status)
		}
	}

	var st struct {
		Records map[string]int `json:"records"`
		Totals  stats          `json:"totals"`
		Window  struct{ Limit int }
	}
	_ = json.Unmarshal([]byte(h.get("/admin/stats").Body), &st)
	if st.Records["accepted"] != 3 || st.Records["rejected"] != 1 || st.Totals.Accepted != 3 || st.Totals.RejectedPayload != 1 {
		t.Errorf("stats: %+v", st)
	}

	for _, bad := range []string{`{`, `{"action":"explode"}`, `{"action":"throttle_429","extra":1}`, `{"action":"throttle_429","delay":"soon"}`} {
		if r := h.post("/admin/chaos/rules", "", bad); r.Status != 400 {
			t.Errorf("rule %s: %d, want 400", bad, r.Status)
		}
	}

	h.addRule(`{"match":{"idempotency_key":"NEW"},"action":"throttle_429"}`)
	if r := h.post("/sms/send", "NEW", sms("+905551234567")); r.Status != 429 {
		t.Fatalf("rule not applied: %d", r.Status)
	}

	if r := h.post("/admin/reset", "", ""); r.Status != 200 {
		t.Fatalf("reset: %d", r.Status)
	}
	if h.records("") != 0 {
		t.Error("reset must empty the idempotency table")
	}
	var after struct {
		Totals stats
		Keys   map[string]keyCount
	}
	_ = json.Unmarshal([]byte(h.get("/admin/stats").Body), &after)
	if after.Totals != (stats{}) || len(after.Keys) != 0 {
		t.Errorf("reset must clear counters: %+v", after)
	}
	if r := h.post("/sms/send", "NEW", sms("+905551234567")); r.Status != 200 {
		t.Errorf("reset must also drop chaos rules: %d", r.Status)
	}
	if r := h.post("/sms/send", "S1", sms("+905551234567")); r.Header.Get("Idempotent-Replay") != "" {
		t.Error("after reset an old key is new again")
	}
}

func TestAdmin_ReadingStateDoesNotConsumeTheSendWindow(t *testing.T) {
	clock := &fakeClock{t: time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)}
	h := newHarness(t, func(c *config.MockProvider) { c.RateLimit = 3 }, clock.Now)

	for i := 0; i < 50; i++ {
		h.get("/admin/stats")
		h.get("/admin/messages")
	}
	for i := 0; i < 3; i++ {
		if r := h.post("/sms/send", fmt.Sprint("k", i), sms("+905551234567")); r.Status != 200 {
			t.Fatalf("send %d after admin reads: %d", i, r.Status)
		}
	}
	if r := h.post("/sms/send", "k3", sms("+905551234567")); r.Status != 429 {
		t.Errorf("window must hold exactly the 3 sends: %d", r.Status)
	}
}
