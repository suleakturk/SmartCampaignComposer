package seed

import (
	"reflect"
	"testing"
	"time"

	"smartcampaigncomposer/internal/contact"
)

var testAnchor = time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)

func TestGenerate_IsDeterministic(t *testing.T) {
	cfg := Config{Seed: 7, Users: 500, Anchor: testAnchor}
	a, b := Generate(cfg), Generate(cfg)
	if !reflect.DeepEqual(a, b) {
		t.Fatal("same config produced different data sets")
	}
}

func TestGenerate_DifferentSeedsDiffer(t *testing.T) {
	a := Generate(Config{Seed: 1, Users: 200, Anchor: testAnchor})
	b := Generate(Config{Seed: 2, Users: 200, Anchor: testAnchor})
	if reflect.DeepEqual(a.Users, b.Users) {
		t.Fatal("different seeds produced identical users")
	}
}

func TestGenerate_DefaultPopulationContainsEdgeCases(t *testing.T) {
	ds := Generate(Config{Seed: DefaultSeed, Users: DefaultUsers, Anchor: testAnchor})
	s := Summarize(ds, testAnchor)

	if s.Users != DefaultUsers {
		t.Fatalf("users = %d, want %d", s.Users, DefaultUsers)
	}
	// Each edge case must be present in meaningful numbers (expected values
	// are roughly 2–6% of 5,000 users; the floors leave room for randomness).
	checks := map[string]int{
		"email missing":       s.EmailMissing,
		"email invalid":       s.EmailInvalid,
		"phone missing":       s.PhoneMissing,
		"phone invalid":       s.PhoneInvalid,
		"sms revoked":         s.Consents["sms"]["revoked"],
		"email revoked":       s.Consents["email"]["revoked"],
		"cart abandoners 30d": s.CartAbandoners30d,
		"UCS-2 forcing names": s.UCS2Names,
		"purchases":           s.Events["purchase"],
	}
	for name, got := range checks {
		if got < 50 {
			t.Errorf("%s = %d, want at least 50", name, got)
		}
	}
	noSMSConsent := s.Users - s.Consents["sms"]["granted"] - s.Consents["sms"]["revoked"]
	if noSMSConsent < 500 {
		t.Errorf("users without any sms consent row = %d, want at least 500", noSMSConsent)
	}
}

func TestGenerate_RowInvariants(t *testing.T) {
	ds := Generate(Config{Seed: DefaultSeed, Users: 2000, Anchor: testAnchor})

	cityCodes := map[string]bool{}
	for _, c := range ds.Cities {
		cityCodes[c.Code] = true
	}
	userIDs := map[int64]bool{}
	for i, u := range ds.Users {
		if u.ID != int64(i+1) {
			t.Fatalf("user ids must be 1..n in order, got %d at %d", u.ID, i)
		}
		userIDs[u.ID] = true
		if !cityCodes[u.CityCode] {
			t.Errorf("user %d has unknown city %q", u.ID, u.CityCode)
		}
		if u.Language != "tr" && u.Language != "en" {
			t.Errorf("user %d has language %q", u.ID, u.Language)
		}
		if !u.CreatedAt.Before(testAnchor) {
			t.Errorf("user %d created at %v, not before anchor", u.ID, u.CreatedAt)
		}
		// A valid-looking address must really be valid, so the missing/invalid
		// counts above measure only the deliberate edge cases.
		if u.Phone != nil && *u.Phone != "" && contact.Phone(*u.Phone) == contact.AddressValid && (*u.Phone)[:3] != "+90" {
			t.Errorf("user %d has unexpected phone %q", u.ID, *u.Phone)
		}
	}

	type key struct {
		user    int64
		channel string
	}
	seen := map[key]bool{}
	for _, c := range ds.Consents {
		k := key{c.UserID, c.Channel}
		if seen[k] {
			t.Fatalf("duplicate consent row %+v", k)
		}
		seen[k] = true
		if !userIDs[c.UserID] {
			t.Fatalf("consent for unknown user %d", c.UserID)
		}
	}

	for _, e := range ds.Events {
		if !userIDs[e.UserID] {
			t.Fatalf("event for unknown user %d", e.UserID)
		}
		if e.OccurredAt.After(testAnchor) {
			t.Errorf("event at %v is after the anchor", e.OccurredAt)
		}
		if (e.Type == "page_view") != (e.Amount == nil) {
			t.Errorf("event %s amount presence is wrong: %v", e.Type, e.Amount)
		}
	}
}

func TestASCII(t *testing.T) {
	tests := map[string]string{
		"Şule":          "sule",
		"Çağrı":         "cagri",
		"İsmail":        "ismail",
		"Muhammed Emin": "muhammedemin",
		"Öztürk":        "ozturk",
		"Ilgın":         "ilgin",
	}
	for in, want := range tests {
		if got := ascii(in); got != want {
			t.Errorf("ascii(%q) = %q, want %q", in, got, want)
		}
	}
}
