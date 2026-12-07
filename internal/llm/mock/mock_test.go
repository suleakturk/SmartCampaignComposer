package mock_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"smartcampaigncomposer/internal/content"
	"smartcampaigncomposer/internal/llm"
	"smartcampaigncomposer/internal/llm/mock"
	"smartcampaigncomposer/internal/segment"
)

var cities = []llm.City{{Code: "istanbul", Name: "İstanbul"}, {Code: "ankara", Name: "Ankara"}}

func eng(b llm.Backend) *llm.Engine {
	return llm.NewEngine(b, llm.Config{Timeout: time.Second, MaxRepairAttempts: 2})
}

// The fixtures must pass the real validators on the first try, for every
// brief; otherwise tests that rely on the default mock would exercise repair
// by accident.
func TestFixtures_PassRealValidators(t *testing.T) {
	for _, brief := range []string{
		"İstanbul'da sepete ürün ekleyip satın almayan müşterilere %10 indirim",
		"Ankara ve İstanbul müşterileri, son 30 günde sepet",
		"Tüm müşteriler",
		"25-35 yaş arası, yaş kriteri olan kampanya",
		"Sepet hatırlatması. Link: https://shop.example.com/sepet Kupon kodu: SEPET30",
	} {
		t.Run(brief, func(t *testing.T) {
			e := eng(mock.New())
			sp, su, err := e.GenerateSegment(context.Background(), llm.SegmentRequest{Brief: brief, Cities: cities})
			if err != nil || !sp.Valid() || len(su.Attempts) != 1 {
				t.Fatalf("segment: err = %v, issues = %v, attempts = %d", err, sp.Issues, len(su.Attempts))
			}
			cp, cu, err := e.StreamContent(context.Background(), llm.ContentRequest{Brief: brief, Channels: []content.Channel{content.SMS, content.Email}}, nil)
			if err != nil || !cp.Valid() || len(cu.Attempts) != 1 {
				t.Fatalf("content: err = %v, issues = %v, attempts = %d", err, cp.Issues, len(cu.Attempts))
			}
		})
	}
}

func TestFixtures_Deterministic(t *testing.T) {
	req := llm.SegmentRequest{Brief: "İstanbul sepet", Cities: cities}
	a, _, _ := eng(mock.New()).GenerateSegment(context.Background(), req)
	b, _, _ := eng(mock.New()).GenerateSegment(context.Background(), req)
	if string(a.Raw) != string(b.Raw) || a.Raw == nil {
		t.Errorf("%s != %s", a.Raw, b.Raw)
	}
}

func TestSegmentFixture_ReflectsBrief(t *testing.T) {
	p, _, err := eng(mock.New()).GenerateSegment(context.Background(), llm.SegmentRequest{
		Brief: "İstanbul'da sepete ekleyip satın almayanlar, yaş 30+", Cities: cities})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, c := range p.Segment.Children {
		got[c.Field] = c.Op
	}
	if got["city"] != segment.OpIn || got["cart_add"] != "performed" || got["purchase"] != "not_performed" {
		t.Errorf("segment = %s", p.Raw)
	}
	if len(p.UnsupportedCriteria) != 1 {
		t.Errorf("unsupported = %v", p.UnsupportedCriteria)
	}
}

// The event window follows an explicit "N gün" in the brief, defaults to 30
// without one and stays inside the range the validator accepts.
func TestSegmentFixture_WindowFromBrief(t *testing.T) {
	for _, tc := range []struct {
		brief string
		want  int
	}{
		{"son 5 günde sepetine ürün ekleyip satın almayan müşterilere %49 indirim", 5},
		{"Son 14 Gün içinde sepete ekleyip satın almayanlar", 14},
		{"sepete ekleyip satın almayanlar, 7gün", 7},
		{"İstanbul'da sepete ekleyip satın almayanlar", 30},
		{"son 0 günde sepet, satın almayan", 1},
		{"son 1000 günde sepet, satın almayan", 365},
		{"son 99999999999999999999 günde sepet, satın almayan", 365},
	} {
		t.Run(tc.brief, func(t *testing.T) {
			p, su, err := eng(mock.New()).GenerateSegment(context.Background(), llm.SegmentRequest{Brief: tc.brief, Cities: cities})
			if err != nil || !p.Valid() || len(su.Attempts) != 1 {
				t.Fatalf("err = %v, issues = %v, attempts = %d", err, p.Issues, len(su.Attempts))
			}
			n := 0
			for _, c := range p.Segment.Children {
				if c.Field != "cart_add" && c.Field != "purchase" {
					continue
				}
				n++
				if c.WithinDays == nil || *c.WithinDays != tc.want {
					t.Errorf("%s within_days = %v, want %d (%s)", c.Field, c.WithinDays, tc.want, p.Raw)
				}
			}
			if n != 2 {
				t.Errorf("want cart_add and purchase conditions, got %s", p.Raw)
			}
		})
	}
}

func TestContentFixture_UsesOnlyBriefLinkAndCoupon(t *testing.T) {
	brief := "Link: https://shop.example.com/sepet Kupon kodu: SEPET30"
	p, _, err := eng(mock.New()).StreamContent(context.Background(), llm.ContentRequest{Brief: brief, Channels: []content.Channel{content.SMS, content.Email}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p.SMSBody, "https://shop.example.com/sepet") || !strings.Contains(p.EmailBody, "SEPET30") {
		t.Errorf("proposal = %+v", p)
	}
}

func TestBackend_RecordsCallsAndHonoursContext(t *testing.T) {
	b := mock.New(mock.WithDelay(time.Second))
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := b.Generate(ctx, llm.Turn{Kind: llm.KindSegment}); err == nil {
		t.Fatal("want context error")
	}
	if len(b.Calls()) != 1 {
		t.Errorf("calls = %d", len(b.Calls()))
	}
	if _, err := mock.New().Generate(context.Background(), llm.Turn{Kind: "nope"}); err == nil {
		t.Error("unknown kind must fail")
	}
}
