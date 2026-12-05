//go:build integration

package audience_test

import (
	"context"
	"strings"
	"testing"

	"smartcampaigncomposer/internal/audience"
	"smartcampaigncomposer/internal/content"
	"smartcampaigncomposer/internal/seed"
	"smartcampaigncomposer/internal/segment"
	"smartcampaigncomposer/internal/testutil/pgtest"
)

// TestRecipientsRenderValidate_OnSeedData runs the three Phase 2 pieces
// together over the real seed audience: audience.Recipients → content.Render
// → content.ValidateRenderedSMS.
//
// THIS IS NOT THE PHASE 6 APPROVAL FLOW and does not replace it. It has no
// transaction, writes no deliveries, takes no campaign versions and does not
// roll anything back. It only shows that the exact per-recipient check
// behaves as designed on a realistic audience. Phase 6 must run the same
// exact check inside the approval transaction, on the recipients it selects
// in that transaction (ARCHITECTURE §6 step 4); the template-level check
// (ValidateSMS) is an early warning, not a substitute.
func TestRecipientsRenderValidate_OnSeedData(t *testing.T) {
	ctx := context.Background()
	pool := pgtest.NewMigratedPool(t)
	ds := seed.Generate(seed.Config{Seed: seed.DefaultSeed, Users: seed.DefaultUsers, Anchor: now})
	if err := seed.Load(ctx, pool, ds, seed.LoadOptions{}); err != nil {
		t.Fatal(err)
	}

	everyone := segment.Node{Field: segment.FieldLanguage, Op: segment.OpNotIn, Values: []string{"zz"}}
	recipients, err := audience.Recipients(ctx, pool, everyone, content.SMS, now)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := audience.Preview(ctx, pool, everyone, []content.Channel{content.SMS}, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(recipients) != preview.Channels[content.SMS].Eligible || len(recipients) == 0 {
		t.Fatalf("recipients = %d, preview eligible = %d", len(recipients), preview.Channels[content.SMS].Eligible)
	}

	// Which recipients must end up UCS-2, decided without using the encoder:
	// a first name with a Turkish letter that GSM-7 lacks (upper-case Ç, Ü,
	// Ö and lower-case ü, ö are in GSM-7; ş ğ ı İ ç are not).
	const notInGSM = "şŞğĞıİç"
	wantUCS2 := 0
	for _, r := range recipients {
		if strings.ContainsAny(r.FirstName, notInGSM) {
			wantUCS2++
		}
	}
	if wantUCS2 == 0 || wantUCS2 == len(recipients) {
		t.Fatalf("seed has %d of %d UCS-2 names: the test would not distinguish anything", wantUCS2, len(recipients))
	}

	run := func(src string) (gsm, ucs2, violations int) {
		t.Helper()
		if issues := content.ValidateSMS(src, content.Options{}); content.HasErrors(issues) {
			t.Fatalf("template %q has errors: %v", src, issues)
		}
		tpl, issues := content.Parse(content.FieldSMSBody, src)
		if len(issues) != 0 {
			t.Fatal(issues)
		}
		for _, r := range recipients {
			text, err := content.Render(tpl, r.Values())
			if err != nil {
				t.Fatalf("render for user %d: %v", r.UserID, err)
			}
			m, issues := content.ValidateRenderedSMS(text)
			switch m.Encoding {
			case content.GSM7:
				gsm++
			case content.UCS2:
				ucs2++
			}
			if content.HasErrors(issues) {
				violations++
			}
			// every recipient with a UCS-2 name must be UCS-2, and nobody else
			if (m.Encoding == content.UCS2) != strings.ContainsAny(r.FirstName, notInGSM) {
				t.Fatalf("user %d (%q): encoding %s, expected by name: %v", r.UserID, r.FirstName, m.Encoding, strings.ContainsAny(r.FirstName, notInGSM))
			}
		}
		return gsm, ucs2, violations
	}

	// Short text: fits for everybody, in either encoding.
	gsm, ucs2, violations := run("Merhaba {{first_name}}, sepetin seni bekliyor")
	t.Logf("short template: %d GSM-7, %d UCS-2, %d violations", gsm, ucs2, violations)
	if gsm+ucs2 != len(recipients) || ucs2 != wantUCS2 || violations != 0 {
		t.Errorf("short: gsm=%d ucs2=%d violations=%d, want ucs2=%d violations=0 of %d", gsm, ucs2, violations, wantUCS2, len(recipients))
	}

	// Long text: 80 fixed characters plus the name. It is fine in GSM-7
	// (limit 160) and too long in UCS-2 (limit 70). The template check can
	// only warn ("may exceed"); the exact check finds precisely the
	// recipients that break the limit.
	long := strings.Repeat("a", 80) + "{{first_name}}"
	if got := content.ValidateSMS(long, content.Options{}); content.HasErrors(got) || len(got) == 0 {
		t.Fatalf("template check should only warn, got %v", got)
	}
	gsm, ucs2, violations = run(long)
	t.Logf("long template: %d GSM-7, %d UCS-2, %d violations", gsm, ucs2, violations)
	if violations != wantUCS2 || violations == 0 {
		t.Errorf("long: violations = %d, want exactly the %d UCS-2 recipients", violations, wantUCS2)
	}
}
