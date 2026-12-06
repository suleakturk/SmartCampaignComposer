//go:build e2e

package e2e

import (
	"testing"
	"time"
)

// checkAllSent asserts that every delivery of a finished campaign was sent.
func checkAllSent(t *testing.T, st statsView, want int) {
	t.Helper()
	if st.Status != "completed" || st.InProgress != 0 {
		t.Errorf("campaign %s with %d in progress, want completed with none", st.Status, st.InProgress)
	}
	if st.Totals.ByStatus["sent"] != want {
		t.Errorf("sent %d of %d; totals %v, failed by reason %v", st.Totals.ByStatus["sent"], want, st.Totals, st.FailedByReason)
	}
}

// ARCHITECTURE §7.8, bulk variant: 2,000 deliveries (1,000 customers, SMS and
// e-mail) with chaos on: 10 % of new requests are accepted and then the
// connection is cut, 5 % get a 5xx and 5 % a 429. Two worker processes share
// the work (one lock owner per channel). Every delivery ends sent, the
// provider holds exactly one acceptance per delivery, and the provider never
// saw more requests for a key than the delivery's attempt_count.
func TestBulkChaos_NoDuplicatesAndEveryDeliveryFinishes(t *testing.T) {
	s := newStack(t, stackOptions{provider: map[string]string{
		"CHAOS_SEED":                   "7",
		"CHAOS_DROP_AFTER_ACCEPT_RATE": "0.10",
		"CHAOS_5XX_RATE":               "0.05",
		"CHAOS_429_RATE":               "0.05",
	}})
	const customers = 1000
	s.seedUsers(customers)
	s.startWorker()
	s.startWorker()

	id, n := s.approvedCampaign("sms", "email")
	if n != 2*customers {
		t.Fatalf("deliveries created: %d, want %d", n, 2*customers)
	}
	checkAllSent(t, s.waitFinished(id, 5*time.Minute), n)
	s.checkNoDuplicates(id)
	sliding := s.checkPerSecond(100)

	st := s.providerStats()
	if st.Totals.DropAfterAccept == 0 || st.Totals.Chaos5xx == 0 || st.Totals.Chaos429 == 0 {
		t.Errorf("chaos did not happen: %+v", st.Totals)
	}
	// Every cut connection followed an acceptance; its retry must have been
	// answered from the record.
	if st.Totals.Replays < st.Totals.DropAfterAccept {
		t.Errorf("%d replays for %d cut connections", st.Totals.Replays, st.Totals.DropAfterAccept)
	}
	if st.Records.Accepted != n {
		t.Errorf("provider records %d acceptances, want %d", st.Records.Accepted, n)
	}
	t.Logf("provider totals %+v; max admitted per calendar second %v; max acceptances per sliding second %v",
		st.Totals, st.Window.MaxAdmittedInSecond, sliding)
}
