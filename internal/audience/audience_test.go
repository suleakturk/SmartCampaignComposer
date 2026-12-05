package audience

import (
	"context"
	"strings"
	"testing"
	"time"

	"smartcampaigncomposer/internal/content"
	"smartcampaigncomposer/internal/segment"
)

func TestClassify(t *testing.T) {
	tests := []struct {
		name    string
		channel content.Channel
		granted bool
		address string
		want    Bucket
	}{
		{"sms eligible", content.SMS, true, "+905321234567", Eligible},
		{"sms eligible with padding", content.SMS, true, " \t+905321234567\u00a0", Eligible},
		{"sms missing empty", content.SMS, true, "", MissingAddress},
		{"sms missing blank", content.SMS, true, "  \u00a0\n", MissingAddress},
		{"sms invalid national format", content.SMS, true, "05321234567", InvalidAddress},
		{"sms invalid inner space", content.SMS, true, "+90 532 123 45 67", InvalidAddress},
		{"email eligible", content.Email, true, "ayse@example.com", Eligible},
		{"email missing", content.Email, true, "", MissingAddress},
		{"email invalid", content.Email, true, "ayse@example", InvalidAddress},
		// consent is checked first, so a revoked user with no address is
		// no_consent, not missing_address
		{"no consent beats missing address", content.SMS, false, "", NoConsent},
		{"no consent beats invalid address", content.Email, false, "nonsense", NoConsent},
		{"no consent with valid address", content.SMS, false, "+905321234567", NoConsent},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Classify(tt.channel, tt.granted, tt.address); got != tt.want {
				t.Errorf("Classify = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestCounts_Total(t *testing.T) {
	if got := (Counts{Eligible: 1, NoConsent: 2, MissingAddress: 3, InvalidAddress: 4}).Total(); got != 10 {
		t.Errorf("Total = %d", got)
	}
}

func TestRecipient_Values(t *testing.T) {
	v := Recipient{FirstName: "Ayşe", LastName: "Yılmaz", CityName: "İstanbul"}.Values()
	if v.FirstName != "Ayşe" || v.LastName != "Yılmaz" || v.City != "İstanbul" {
		t.Errorf("values = %+v", v)
	}
}

// Invalid input must be rejected before any query runs: the Querier is nil,
// so reaching the database would panic.
func TestPreviewAndRecipients_RejectBadInputBeforeQuerying(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	ok := segment.Node{Field: segment.FieldCity, Op: segment.OpEq, Values: []string{"ankara"}}
	bad := segment.Node{Field: "password", Op: segment.OpEq, Values: []string{"x"}}

	tests := []struct {
		name string
		run  func() error
		want string
	}{
		{"no channels", func() error { _, err := Preview(ctx, nil, ok, nil, now); return err }, "at least one channel"},
		{"unknown channel", func() error { _, err := Preview(ctx, nil, ok, []content.Channel{"push"}, now); return err }, "unknown channel"},
		{"duplicate channel", func() error {
			_, err := Preview(ctx, nil, ok, []content.Channel{content.SMS, content.SMS}, now)
			return err
		}, "listed twice"},
		{"invalid segment", func() error { _, err := Preview(ctx, nil, bad, []content.Channel{content.SMS}, now); return err }, "segment is invalid"},
		{"zero time", func() error { _, err := Preview(ctx, nil, ok, []content.Channel{content.SMS}, time.Time{}); return err }, "Now is required"},
		{"recipients unknown channel", func() error { _, err := Recipients(ctx, nil, ok, "push", now); return err }, "unknown channel"},
		{"recipients invalid segment", func() error { _, err := Recipients(ctx, nil, bad, content.SMS, now); return err }, "segment is invalid"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.run()
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestBucketExpr_OrderAndParameters(t *testing.T) {
	expr := bucketExpr("c_sms", "u.phone", "$7", "$6")
	order := []string{"no_consent", "missing_address", "invalid_address", "eligible"}
	last := -1
	for _, b := range order {
		i := strings.Index(expr, "'"+b+"'")
		if i < 0 || i < last {
			t.Fatalf("bucket %s missing or out of order in %s", b, expr)
		}
		last = i
	}
	for _, want := range []string{"$6::text", "$7::text"} {
		if !strings.Contains(expr, want) {
			t.Errorf("expression lacks %s: %s", want, expr)
		}
	}
	if strings.ContainsAny(strings.ReplaceAll(expr, "'", ""), `"\;`) {
		t.Errorf("unexpected characters in %s", expr)
	}
}
