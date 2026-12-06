//go:build e2e

package e2e

import (
	"testing"
	"time"
)

// The 100 messages/second/channel guarantee belongs to the sender (D-10). The
// provider limit is set to 1,000 here, so the provider does not enforce
// anything and its counters show what the worker actually sent: at most 100
// new requests per channel in every calendar second, and at most 100
// acceptances in every sliding one-second window, with both channels sending
// at once. A lower bound on the peak shows the test really ran near the limit
// (otherwise it would pass trivially).
func TestRate_AtMost100PerSecondPerChannelSeenByTheProvider(t *testing.T) {
	s := newStack(t, stackOptions{})
	const customers = 1500
	s.seedUsers(customers)
	s.startWorker()

	id, n := s.approvedCampaign("sms", "email")
	checkAllSent(t, s.waitFinished(id, 3*time.Minute), n)
	s.checkNoDuplicates(id)
	sliding := s.checkPerSecond(100)

	st := s.providerStats()
	for _, ch := range []string{"sms", "email"} {
		if peak := st.Window.MaxAdmittedInSecond[ch]; peak < 50 {
			t.Errorf("%s peaked at %d requests per second; the test did not load the sender", ch, peak)
		}
	}
	if st.Totals.WindowThrottled != 0 {
		t.Errorf("provider throttled %d requests with a limit of 1000", st.Totals.WindowThrottled)
	}
	t.Logf("max admitted per calendar second %v; max acceptances per sliding second %v",
		st.Window.MaxAdmittedInSecond, sliding)
}

// The same load against a provider whose limit is exactly 100 per second, as
// in docker compose. Here the provider enforces the limit, so the per-second
// counts prove nothing about the sender; what this test checks is that every
// message still goes out exactly once. How many requests the provider
// throttled is logged, not asserted: the sender's bound at the provider holds
// only while the delay between the start gate and the provider varies by less
// than 50 ms (ARCHITECTURE §7.2, PROGRESS Phase 4).
func TestRate_AgainstAProviderLimitOfExactly100EverythingIsSentOnce(t *testing.T) {
	s := newStack(t, stackOptions{provider: map[string]string{"PROVIDER_RATE_LIMIT": "100"}})
	const customers = 1000
	s.seedUsers(customers)
	s.startWorker()

	id, n := s.approvedCampaign("sms", "email")
	checkAllSent(t, s.waitFinished(id, 3*time.Minute), n)
	s.checkNoDuplicates(id)
	s.checkPerSecond(100)

	st := s.providerStats()
	t.Logf("provider window_throttled = %d; max admitted per calendar second %v",
		st.Totals.WindowThrottled, st.Window.MaxAdmittedInSecond)
}
