//go:build integration

// Package campaigntest builds a small, known customer base and a campaign
// service with a scripted model for the campaign and API integration tests.
package campaigntest

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"smartcampaigncomposer/internal/campaign"
	"smartcampaigncomposer/internal/llm"
	"smartcampaigncomposer/internal/llm/mock"
	"smartcampaigncomposer/internal/testutil/pgtest"
)

// Env is a migrated database, a scripted model and a Service on top.
type Env struct {
	T     *testing.T
	Pool  *pgxpool.Pool
	Svc   *campaign.Service
	Model *mock.Backend
	Users Users
}

// Users are the ids of the seeded customers (see Seed).
type Users struct {
	Ayse, Mehmet, Zeynep, Can, Elif, Ali int64
}

// Segment is the segment of Scenario: Istanbul customers who added to the
// cart in the last 30 days and did not buy.
const Segment = `{"op":"and","children":[` +
	`{"field":"city","op":"in","values":["istanbul"]},` +
	`{"field":"cart_add","op":"performed","within_days":30},` +
	`{"field":"purchase","op":"not_performed","within_days":30}]}`

// SMSBody and the e-mail texts of Scenario.
const (
	SMSBody      = "Merhaba {{first_name}}, sepetin seni bekliyor."
	EmailSubject = "Sepetin seni bekliyor"
	EmailBody    = "Merhaba {{first_name}},\n\nÜrünler seni bekliyor."
)

// Scenario is the default scripted model: the segment above and the texts
// above, for the requested channels.
func Scenario(_ int, t llm.Turn) (json.RawMessage, error) {
	if t.Kind == llm.KindSegment {
		return json.RawMessage(`{"segment":` + Segment + `,"unsupported_criteria":["Yaş 25-35"]}`), nil
	}
	m := map[string]string{}
	if slices.Contains(t.Channels, "sms") {
		m["sms_body"] = SMSBody
	}
	if slices.Contains(t.Channels, "email") {
		m["email_subject"], m["email_body"] = EmailSubject, EmailBody
	}
	return json.Marshal(m)
}

// New creates the environment. opts customise the mock backend; with none it
// uses Scenario.
func New(t *testing.T, opts ...mock.Option) *Env {
	t.Helper()
	pool := pgtest.NewMigratedPool(t)
	if len(opts) == 0 {
		opts = []mock.Option{mock.WithScenario(Scenario)}
	}
	model := mock.New(opts...)
	e := &Env{T: t, Pool: pool, Model: model}
	e.Users = Seed(t, pool)
	e.Svc = campaign.New(campaign.Config{
		Pool: pool, DeliveryDeadline: 30 * time.Minute,
		LLM:    llm.NewEngine(model, llm.Config{Timeout: 2 * time.Second, MaxRepairAttempts: 2}),
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	return e
}

// WithLLM replaces the service's model (used to set another timeout).
func (e *Env) WithLLM(cfg llm.Config, model llm.Backend) {
	e.Svc = campaign.New(campaign.Config{
		Pool: e.Pool, DeliveryDeadline: 30 * time.Minute, LLM: llm.NewEngine(model, cfg),
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
}

// Exec runs SQL and fails the test on error.
func (e *Env) Exec(sql string, args ...any) {
	e.T.Helper()
	if _, err := e.Pool.Exec(context.Background(), sql, args...); err != nil {
		e.T.Fatalf("exec %q: %v", sql, err)
	}
}

// Count runs a count query.
func (e *Env) Count(sql string, args ...any) int {
	e.T.Helper()
	var n int
	if err := e.Pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		e.T.Fatalf("query %q: %v", sql, err)
	}
	return n
}

// Seed inserts two cities and six customers:
//
//	Ayşe    İstanbul  valid phone and e-mail, both consents granted
//	Mehmet  İstanbul  valid, SMS granted, e-mail revoked; bought recently
//	Zeynep  İstanbul  no phone, valid e-mail, both granted
//	Can     İstanbul  invalid phone and e-mail, both granted
//	Elif    Ankara    valid, both granted
//	Ali     İstanbul  valid, no consent rows at all
//
// Everyone except Elif added to the cart 5 days ago; Mehmet also bought 2
// days ago. So Segment matches Ayşe, Zeynep, Can and Ali.
func Seed(t *testing.T, pool *pgxpool.Pool) Users {
	t.Helper()
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("seed %q: %v", sql, err)
		}
	}
	exec(`INSERT INTO cities (code, name) VALUES ('istanbul', 'İstanbul'), ('ankara', 'Ankara')`)
	add := func(first, last, city string, phone, email *string) int64 {
		var id int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO users (first_name, last_name, email, phone, city_code, language, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, 'tr', now(), now()) RETURNING id`, first, last, email, phone, city).Scan(&id); err != nil {
			t.Fatalf("seed user: %v", err)
		}
		return id
	}
	p := func(s string) *string { return &s }
	var u Users
	u.Ayse = add("Ayşe", "Yılmaz", "istanbul", p("+905551110001"), p("ayse@example.com"))
	u.Mehmet = add("Mehmet", "Kaya", "istanbul", p("+905551110002"), p("mehmet@example.com"))
	u.Zeynep = add("Zeynep", "Demir", "istanbul", nil, p("zeynep@example.com"))
	u.Can = add("Can", "Öz", "istanbul", p("12345"), p("not-an-email"))
	u.Elif = add("Elif", "Şahin", "ankara", p("+905551110005"), p("elif@example.com"))
	u.Ali = add("Ali", "Veli", "istanbul", p("+905551110006"), p("ali@example.com"))

	consent := func(user int64, channel, status string) {
		exec(`INSERT INTO user_consents (user_id, channel, status, updated_at) VALUES ($1, $2, $3, now())`, user, channel, status)
	}
	for _, id := range []int64{u.Ayse, u.Zeynep, u.Can, u.Elif} {
		consent(id, "sms", "granted")
		consent(id, "email", "granted")
	}
	consent(u.Mehmet, "sms", "granted")
	consent(u.Mehmet, "email", "revoked")

	for _, id := range []int64{u.Ayse, u.Mehmet, u.Zeynep, u.Can, u.Ali} {
		exec(`INSERT INTO events (user_id, type, occurred_at) VALUES ($1, 'cart_add', now() - interval '5 days')`, id)
	}
	exec(`INSERT INTO events (user_id, type, amount, occurred_at) VALUES ($1, 'purchase', 99.90, now() - interval '2 days')`, u.Mehmet)
	return u
}

// Ready creates a campaign and takes it to content_ready through the service:
// generated segment, generated content. It returns the campaign.
func (e *Env) Ready(channels ...string) campaign.Campaign {
	e.T.Helper()
	ctx := context.Background()
	if len(channels) == 0 {
		channels = []string{"sms", "email"}
	}
	c, err := e.Svc.Create(ctx, campaign.CreateInput{Name: "Sepet", Brief: "İstanbul'da sepeti bırakanlar", Channels: channels})
	if err != nil {
		e.T.Fatalf("create: %v", err)
	}
	if _, err := e.Svc.GenerateSegment(ctx, c.ID); err != nil {
		e.T.Fatalf("generate segment: %v", err)
	}
	if _, err := e.Svc.GenerateContent(ctx, c.ID, nil); err != nil {
		e.T.Fatalf("generate content: %v", err)
	}
	c, err = e.Svc.Get(ctx, c.ID)
	if err != nil {
		e.T.Fatal(err)
	}
	if c.Status != campaign.StatusContentReady {
		e.T.Fatalf("status = %s, want content_ready", c.Status)
	}
	return c
}
