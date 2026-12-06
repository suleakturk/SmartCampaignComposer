//go:build e2e

// Package e2e runs the real api, worker and mock-provider binaries as
// operating-system processes against isolated Postgres databases and checks
// the delivery guarantees end to end: a lost acknowledgement or a killed
// worker never produces a second acceptance, the provider never sees more
// requests for a delivery than its attempt_count, and no channel sends more
// than 100 requests in a second (ARCHITECTURE §7.8, §12).
//
// The binaries are built once, with -race, in TestMain. Each test gets its own
// scc and provider databases (internal/testutil/pgtest), so tests do not share
// state. The package needs the build tags "integration" (for pgtest) and
// "e2e"; run it with `make test-e2e`.
package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"smartcampaigncomposer/internal/store"
	"smartcampaigncomposer/internal/testutil/pgtest"
)

// ── binaries ─────────────────────────────────────────────────────────────────

var binDir string

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	dir, err := os.MkdirTemp("", "scc-e2e-bin-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e: temp dir:", err)
		return 1
	}
	defer func() { _ = os.RemoveAll(dir) }()
	// -race: a data race in a binary makes it exit with a non-zero status,
	// which stop() reports as a test failure.
	build := exec.Command("go", "build", "-race", "-o", dir+string(os.PathSeparator),
		"./cmd/api", "./cmd/worker", "./cmd/mockprovider")
	build.Dir = filepath.Join("..", "..")
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "e2e: building binaries failed: %v\n%s", err, out)
		return 1
	}
	binDir = dir
	return m.Run()
}

// ── processes ────────────────────────────────────────────────────────────────

// syncBuffer collects a process's output; the process writes from its own
// goroutines while the test may read it.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// proc is one running binary.
type proc struct {
	t      *testing.T
	name   string
	base   string // http://127.0.0.1:port
	cmd    *exec.Cmd
	out    *syncBuffer
	done   chan struct{}
	err    error // exit error, valid after done is closed
	killed bool
}

// startProc starts binary bin with exactly env (nothing is inherited from the
// test's environment) and waits until readyPath answers 200.
func startProc(t *testing.T, name, bin string, env map[string]string, addrKey, readyPath string) *proc {
	t.Helper()
	addr := freeAddr(t)
	env[addrKey] = addr
	p := &proc{t: t, name: name, base: "http://" + addr, out: &syncBuffer{}, done: make(chan struct{})}
	p.cmd = exec.Command(filepath.Join(binDir, bin))
	for k, v := range env {
		p.cmd.Env = append(p.cmd.Env, k+"="+v)
	}
	p.cmd.Stdout, p.cmd.Stderr = p.out, p.out
	if err := p.cmd.Start(); err != nil {
		t.Fatalf("start %s: %v", name, err)
	}
	go func() { p.err = p.cmd.Wait(); close(p.done) }()
	t.Cleanup(func() {
		p.stop()
		if t.Failed() {
			t.Logf("── %s output (last lines) ──\n%s", name, tail(p.out.String(), 60))
		}
	})

	deadline := time.Now().Add(60 * time.Second)
	for {
		select {
		case <-p.done:
			t.Fatalf("%s exited during start-up: %v\n%s", name, p.err, tail(p.out.String(), 60))
		default:
		}
		if status, _ := get(p.base+readyPath, nil); status == http.StatusOK {
			return p
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s did not become ready at %s", name, readyPath)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// stop ends the process with SIGTERM (graceful shutdown) and reports a
// non-zero exit or a data race. A killed process is not checked again.
func (p *proc) stop() {
	p.t.Helper()
	select {
	case <-p.done:
	default:
		_ = p.cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-p.done:
		case <-time.After(30 * time.Second):
			_ = p.cmd.Process.Kill()
			<-p.done
			p.t.Errorf("%s did not stop within 30s of SIGTERM", p.name)
			return
		}
	}
	if p.killed {
		return
	}
	if p.err != nil {
		p.t.Errorf("%s exited with %v", p.name, p.err)
	}
	if strings.Contains(p.out.String(), "WARNING: DATA RACE") {
		p.t.Errorf("%s reported a data race", p.name)
	}
}

// kill ends the process with SIGKILL: no shutdown code runs, nothing is
// written back, the operating system closes its sockets.
func (p *proc) kill() {
	p.t.Helper()
	p.killed = true
	if err := p.cmd.Process.Signal(syscall.SIGKILL); err != nil {
		p.t.Fatalf("kill %s: %v", p.name, err)
	}
	<-p.done
	if strings.Contains(p.out.String(), "WARNING: DATA RACE") {
		p.t.Errorf("%s reported a data race before it was killed", p.name)
	}
}

func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	return addr
}

func tail(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// ── the stack ────────────────────────────────────────────────────────────────

// stack is one isolated system: two databases, a mock provider, the API and
// any number of workers.
type stack struct {
	t            *testing.T
	sccURL       string
	scc, prov    *pgxpool.Pool
	provider     *proc
	api          *proc
	workerEnv    map[string]string
	workerNumber int
}

type stackOptions struct {
	// provider overrides the mock provider environment.
	provider map[string]string
	// worker overrides the worker environment.
	worker map[string]string
}

func newStack(t *testing.T, o stackOptions) *stack {
	t.Helper()
	sccURL := pgtest.NewDatabase(t, store.DatabaseSCC)
	provURL := pgtest.NewDatabase(t, store.DatabaseProvider)
	s := &stack{t: t, sccURL: sccURL, scc: pgtest.NewPool(t, sccURL), prov: pgtest.NewPool(t, provURL)}

	penv := map[string]string{
		"PROVIDER_DATABASE_URL": provURL,
		"PROVIDER_ADMIN":        "true",
		// Far above the worker's 100/s, so the provider measures the sender
		// instead of enforcing the limit itself.
		"PROVIDER_RATE_LIMIT": "1000",
	}
	for k, v := range o.provider {
		penv[k] = v
	}
	s.provider = startProc(t, "mock-provider", "mockprovider", penv, "PROVIDER_HTTP_ADDR", "/healthz")

	s.api = startProc(t, "api", "api", map[string]string{
		"DATABASE_URL": sccURL,
		"LLM_PROVIDER": "mock",
	}, "API_HTTP_ADDR", "/readyz")

	s.workerEnv = map[string]string{
		"DATABASE_URL":      sccURL,
		"PROVIDER_BASE_URL": s.provider.base,
		"RETRY_BASE":        "50ms",
		"RETRY_CAP":         "500ms",
		// A short heartbeat keeps the handover grace near its floor
		// (ReservationTTL + 1 s); the defaults would add a second.
		"LOCK_HEARTBEAT_INTERVAL": "200ms",
		"LOCK_HEARTBEAT_TIMEOUT":  "100ms",
	}
	for k, v := range o.worker {
		s.workerEnv[k] = v
	}
	return s
}

// startWorker starts one more worker process with the stack's worker settings.
func (s *stack) startWorker() *proc {
	s.t.Helper()
	s.workerNumber++
	env := map[string]string{}
	for k, v := range s.workerEnv {
		env[k] = v
	}
	return startProc(s.t, fmt.Sprintf("worker-%d", s.workerNumber), "worker", env, "WORKER_HTTP_ADDR", "/readyz")
}

// ── customers ────────────────────────────────────────────────────────────────

// testCity is the only city of the e2e customers; the segment selects it.
const testCity = "testkent"

// seedUsers inserts n customers in testCity with a valid phone and e-mail and
// both consents granted. Names are ASCII so that every SMS stays GSM-7.
func (s *stack) seedUsers(n int) {
	s.t.Helper()
	s.exec(`INSERT INTO cities (code, name) VALUES ($1, 'Testkent') ON CONFLICT DO NOTHING`, testCity)
	s.exec(`
		INSERT INTO users (first_name, last_name, email, phone, city_code, language, created_at, updated_at)
		SELECT 'Deniz', 'Test' || g, 'e2e-' || g || '@example.com', '+90555' || lpad(g::text, 7, '0'),
		       $2, 'tr', now(), now()
		FROM generate_series(1, $1) AS g`, n, testCity)
	s.exec(`
		INSERT INTO user_consents (user_id, channel, status, updated_at)
		SELECT u.id, ch, 'granted', now() FROM users u CROSS JOIN unnest(ARRAY['sms', 'email']) AS ch`)
}

func (s *stack) exec(sql string, args ...any) {
	s.t.Helper()
	if _, err := s.scc.Exec(context.Background(), sql, args...); err != nil {
		s.t.Fatalf("exec %q: %v", sql, err)
	}
}

func count(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatalf("query %q: %v", sql, err)
	}
	return n
}

// ── API ──────────────────────────────────────────────────────────────────────

type campaignView struct {
	ID             string `json:"id"`
	Status         string `json:"status"`
	SegmentVersion int    `json:"segment_version"`
	ContentVersion int    `json:"content_version"`
}

type approveResult struct {
	Status            string `json:"status"`
	DeliveriesCreated int    `json:"deliveries_created"`
}

type statsView struct {
	Status     string `json:"status"`
	Finished   bool   `json:"finished"`
	InProgress int    `json:"in_progress"`
	Totals     struct {
		Total    int            `json:"total"`
		ByStatus map[string]int `json:"by_status"`
	} `json:"totals"`
	FailedByReason map[string]int `json:"failed_by_reason"`
}

// approvedCampaign drives the API the way the UI does, with a segment and
// content written by hand (the mock model is not needed for that): create,
// save the segment (every customer in testCity), save the content, approve.
// It returns the campaign id and the number of deliveries created.
func (s *stack) approvedCampaign(channels ...string) (string, int) {
	s.t.Helper()
	var c campaignView
	s.call(http.MethodPost, "/api/v1/campaigns", map[string]any{
		"name": "E2E", "brief": "Testkent müşterilerine kısa bir duyuru", "channels": channels,
	}, http.StatusCreated, &c)

	segment := json.RawMessage(`{"field":"city","op":"in","values":["` + testCity + `"]}`)
	s.call(http.MethodPut, "/api/v1/campaigns/"+c.ID+"/segment", map[string]any{
		"segment": segment, "base_segment_version": c.SegmentVersion,
	}, http.StatusOK, nil)
	s.call(http.MethodGet, "/api/v1/campaigns/"+c.ID, nil, http.StatusOK, &c)

	content := map[string]any{"base_content_version": c.ContentVersion}
	for _, ch := range channels {
		switch ch {
		case "sms":
			content["sms_body"] = "Merhaba {{first_name}}, yeni sezon urunleri magazada."
		case "email":
			content["email_subject"] = "Yeni sezon"
			content["email_body"] = "Merhaba {{first_name}},\n\nYeni sezon urunleri magazada."
		}
	}
	s.call(http.MethodPut, "/api/v1/campaigns/"+c.ID+"/content", content, http.StatusOK, nil)
	s.call(http.MethodGet, "/api/v1/campaigns/"+c.ID, nil, http.StatusOK, &c)
	if c.Status != "content_ready" {
		s.t.Fatalf("campaign status %q, want content_ready", c.Status)
	}

	var res approveResult
	s.call(http.MethodPost, "/api/v1/campaigns/"+c.ID+"/approve", map[string]any{
		"segment_version": c.SegmentVersion, "content_version": c.ContentVersion,
	}, http.StatusOK, &res)
	if res.Status != "sending" {
		s.t.Fatalf("approve: status %q, want sending", res.Status)
	}
	return c.ID, res.DeliveriesCreated
}

// stats reads the campaign statistics through the API.
func (s *stack) stats(id string) statsView {
	s.t.Helper()
	var st statsView
	s.call(http.MethodGet, "/api/v1/campaigns/"+id+"/stats", nil, http.StatusOK, &st)
	return st
}

// waitFinished polls the campaign statistics until the campaign has finished.
func (s *stack) waitFinished(id string, timeout time.Duration) statsView {
	s.t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		st := s.stats(id)
		if st.Finished {
			return st
		}
		if time.Now().After(deadline) {
			s.t.Fatalf("campaign %s not finished after %v: %+v", id, timeout, st)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// call sends a JSON request to the API and decodes the answer into out.
func (s *stack) call(method, path string, body any, want int, out any) {
	s.t.Helper()
	status, b := do(method, s.api.base+path, body)
	if status != want {
		s.t.Fatalf("%s %s: status %d, want %d: %s", method, path, status, want, b)
	}
	if out != nil {
		if err := json.Unmarshal(b, out); err != nil {
			s.t.Fatalf("%s %s: decode %s: %v", method, path, b, err)
		}
	}
}

func get(url string, out any) (int, []byte) {
	status, b := do(http.MethodGet, url, nil)
	if out != nil && status == http.StatusOK {
		_ = json.Unmarshal(b, out)
	}
	return status, b
}

func do(method, url string, body any) (int, []byte) {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, []byte(err.Error())
		}
		r = bytes.NewReader(b)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, url, r)
	if err != nil {
		return 0, []byte(err.Error())
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, []byte(err.Error())
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

// ── provider admin ───────────────────────────────────────────────────────────

type keyCount struct {
	Requests int `json:"requests"`
	Accepted int `json:"accepted"`
}

type providerStats struct {
	Records struct {
		Accepted int `json:"accepted"`
		Rejected int `json:"rejected"`
	} `json:"records"`
	Totals struct {
		Requests        int `json:"requests"`
		Accepted        int `json:"accepted"`
		Replays         int `json:"replays"`
		WindowThrottled int `json:"window_throttled"`
		Chaos5xx        int `json:"chaos_5xx"`
		Chaos429        int `json:"chaos_429"`
		DropAfterAccept int `json:"drop_after_accept"`
	} `json:"totals"`
	Window struct {
		AdmittedPerSecond   map[string]map[string]int `json:"admitted_per_second"`
		MaxAdmittedInSecond map[string]int            `json:"max_admitted_in_second"`
	} `json:"window"`
	Keys map[string]keyCount `json:"keys"`
}

func (s *stack) providerStats() providerStats {
	s.t.Helper()
	var st providerStats
	status, b := get(s.provider.base+"/admin/stats", nil)
	if status != http.StatusOK {
		s.t.Fatalf("provider stats: %d %s", status, b)
	}
	if err := json.Unmarshal(b, &st); err != nil {
		s.t.Fatalf("provider stats: %v %s", err, b)
	}
	return st
}

func (s *stack) addRule(rule string) {
	s.t.Helper()
	status, b := do(http.MethodPost, s.provider.base+"/admin/chaos/rules", json.RawMessage(rule))
	if status != http.StatusCreated {
		s.t.Fatalf("add chaos rule: %d %s", status, b)
	}
}

// ── checks ───────────────────────────────────────────────────────────────────

// checkNoDuplicates compares both databases and the provider's counters for
// campaign id. For every delivery: the provider saw at most attempt_count
// requests for its key (D-17) and accepted it at most once, and a sent
// delivery carries the id of that acceptance. Across the provider: one record
// per key, at most one accepted message per recipient and channel, no record
// for a key that is not a delivery, and as many acceptances as sent
// deliveries.
func (s *stack) checkNoDuplicates(id string) {
	s.t.Helper()
	ctx := context.Background()
	st := s.providerStats()

	type rec struct{ outcome, msgID string }
	records := map[string]rec{}
	prows, err := s.prov.Query(ctx, `SELECT idempotency_key, outcome, coalesce(provider_msg_id, '') FROM idempotency_records`)
	if err != nil {
		s.t.Fatal(err)
	}
	for prows.Next() {
		var k string
		var r rec
		if err := prows.Scan(&k, &r.outcome, &r.msgID); err != nil {
			s.t.Fatal(err)
		}
		records[k] = r
	}
	prows.Close()

	rows, err := s.scc.Query(ctx, `
		SELECT id::text, status, attempt_count, coalesce(provider_message_id, '')
		FROM deliveries WHERE campaign_id = $1`, id)
	if err != nil {
		s.t.Fatal(err)
	}
	deliveries, sent := map[string]bool{}, 0
	for rows.Next() {
		var did, status, pid string
		var attempts int
		if err := rows.Scan(&did, &status, &attempts, &pid); err != nil {
			s.t.Fatal(err)
		}
		deliveries[did] = true
		k := st.Keys[did]
		if k.Requests > attempts {
			s.t.Errorf("delivery %s: provider saw %d requests, attempt_count is %d", did, k.Requests, attempts)
		}
		if k.Accepted > 1 {
			s.t.Errorf("delivery %s: accepted %d times", did, k.Accepted)
		}
		if status == "sent" {
			sent++
			if r := records[did]; r.outcome != "accepted" || r.msgID != pid {
				s.t.Errorf("delivery %s is sent with provider id %q, provider record %+v", did, pid, r)
			}
		}
	}
	rows.Close()

	for k := range records {
		if !deliveries[k] {
			s.t.Errorf("provider has a record for %s, which is not a delivery of the campaign", k)
		}
	}
	if n := count(s.t, s.prov, `SELECT count(*) - count(DISTINCT idempotency_key) FROM idempotency_records`); n != 0 {
		s.t.Errorf("provider has %d duplicate records", n)
	}
	if n := count(s.t, s.prov, `
		SELECT count(*) FROM (SELECT 1 FROM idempotency_records WHERE outcome = 'accepted'
		                      GROUP BY channel, recipient HAVING count(*) > 1) AS d`); n != 0 {
		s.t.Errorf("%d recipient/channel pairs were accepted more than once", n)
	}
	if accepted := count(s.t, s.prov, `SELECT count(*) FROM idempotency_records WHERE outcome = 'accepted'`); accepted != sent {
		s.t.Errorf("provider accepted %d messages, %d deliveries are sent", accepted, sent)
	}
}

// checkPerSecond asserts that the provider admitted at most limit new
// requests per channel in every calendar second (its own counter) and, from
// the acceptance times in its database, in every sliding one-second window.
// It returns the largest sliding-window count per channel.
func (s *stack) checkPerSecond(limit int) map[string]int {
	s.t.Helper()
	st := s.providerStats()
	for ch, n := range st.Window.MaxAdmittedInSecond {
		if n > limit {
			s.t.Errorf("%s: provider admitted %d requests in one calendar second (limit %d); per second: %v",
				ch, n, limit, st.Window.AdmittedPerSecond[ch])
		}
	}
	sliding := map[string]int{}
	for _, ch := range []string{"sms", "email"} {
		rows, err := s.prov.Query(context.Background(),
			`SELECT created_at FROM idempotency_records WHERE channel = $1 ORDER BY created_at`, ch)
		if err != nil {
			s.t.Fatal(err)
		}
		var at []time.Time
		for rows.Next() {
			var ts time.Time
			if err := rows.Scan(&ts); err != nil {
				s.t.Fatal(err)
			}
			at = append(at, ts)
		}
		rows.Close()
		sliding[ch] = maxInWindow(at, time.Second)
		if sliding[ch] > limit {
			s.t.Errorf("%s: %d acceptances in a sliding one-second window (limit %d)", ch, sliding[ch], limit)
		}
	}
	return sliding
}

// maxInWindow is the largest number of times in any half-open window w.
func maxInWindow(at []time.Time, w time.Duration) int {
	sort.Slice(at, func(i, j int) bool { return at[i].Before(at[j]) })
	best, j := 0, 0
	for i := range at {
		for at[i].Sub(at[j]) >= w {
			j++
		}
		best = max(best, i-j+1)
	}
	return best
}
