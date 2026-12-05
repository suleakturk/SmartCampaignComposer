package seed

import (
	"time"

	"smartcampaigncomposer/internal/contact"
)

// Stats summarises a data set. cmd/seed logs it and tests compare it with
// what the database contains after loading.
type Stats struct {
	Users        int
	Cities       int
	EmailMissing int
	EmailInvalid int
	PhoneMissing int
	PhoneInvalid int
	Consents     map[string]map[string]int // channel -> status -> count
	Events       map[string]int            // type -> count
	// CartAbandoners30d: users with a cart_add in the 30 days before the
	// anchor and no purchase in that window (the case study's example brief).
	CartAbandoners30d int
	// UCS2Names: users whose first name contains a character outside GSM-7's
	// basic set, which forces UCS-2 SMS encoding when personalised.
	UCS2Names int
}

// Summarize computes Stats for ds relative to anchor.
func Summarize(ds Dataset, anchor time.Time) Stats {
	s := Stats{
		Users:    len(ds.Users),
		Cities:   len(ds.Cities),
		Consents: map[string]map[string]int{"sms": {}, "email": {}},
		Events:   map[string]int{},
	}
	for _, u := range ds.Users {
		switch contact.Email(deref(u.Email)) {
		case contact.AddressMissing:
			s.EmailMissing++
		case contact.AddressInvalid:
			s.EmailInvalid++
		}
		switch contact.Phone(deref(u.Phone)) {
		case contact.AddressMissing:
			s.PhoneMissing++
		case contact.AddressInvalid:
			s.PhoneInvalid++
		}
		if hasNonGSMBasicTurkish(u.FirstName) {
			s.UCS2Names++
		}
	}
	for _, c := range ds.Consents {
		s.Consents[c.Channel][c.Status]++
	}

	windowStart := anchor.Add(-30 * 24 * time.Hour)
	cart := map[int64]bool{}
	bought := map[int64]bool{}
	for _, e := range ds.Events {
		s.Events[e.Type]++
		if e.OccurredAt.Before(windowStart) {
			continue
		}
		switch e.Type {
		case "cart_add":
			cart[e.UserID] = true
		case "purchase":
			bought[e.UserID] = true
		}
	}
	for id := range cart {
		if !bought[id] {
			s.CartAbandoners30d++
		}
	}
	return s
}

// hasNonGSMBasicTurkish reports whether s contains a Turkish letter missing
// from the GSM-7 basic table. The full encoder lives in internal/content
// (phase 2); this is only for seed statistics.
func hasNonGSMBasicTurkish(s string) bool {
	for _, r := range s {
		switch r {
		case 'ş', 'Ş', 'ğ', 'Ğ', 'ı', 'İ', 'ç':
			return true
		}
	}
	return false
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
