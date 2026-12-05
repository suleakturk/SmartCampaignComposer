package mockprovider

import (
	"fmt"
	"math"
	"testing"
	"time"
)

func TestChaos_DecisionIsAPureFunctionOfSeedKeyAndNumber(t *testing.T) {
	rates := chaosRates{Seed: 7, Err5xx: 0.2, Throttle429: 0.1, Permanent: 0.1, DropAccepted: 0.1,
		LatencyMin: time.Millisecond, LatencyMax: 9 * time.Millisecond}
	a, b := newChaos(rates), newChaos(rates)
	for i := 0; i < 500; i++ {
		key := fmt.Sprintf("key-%d", i)
		for n := 1; n <= 3; n++ {
			da, db := a.decide(ChannelSMS, key, n), b.decide(ChannelSMS, key, n)
			if da != db {
				t.Fatalf("same seed, different decision for %s #%d: %+v vs %+v", key, n, da, db)
			}
			// Asking again, in any order, gives the same answer: no hidden stream.
			if again := a.decide(ChannelSMS, key, n); again != da {
				t.Fatalf("decision for %s #%d changed on the second call", key, n)
			}
		}
	}
}

func TestChaos_SeedAndRequestNumberChangeOutcomes(t *testing.T) {
	rates := chaosRates{Seed: 1, Err5xx: 0.5}
	other := rates
	other.Seed = 2
	a, b := newChaos(rates), newChaos(other)
	seedDiffers, numberDiffers := false, false
	for i := 0; i < 200; i++ {
		key := fmt.Sprintf("k%d", i)
		if a.decide(ChannelSMS, key, 1).Action != b.decide(ChannelSMS, key, 1).Action {
			seedDiffers = true
		}
		if a.decide(ChannelSMS, key, 1).Action != a.decide(ChannelSMS, key, 2).Action {
			numberDiffers = true
		}
	}
	if !seedDiffers {
		t.Error("a different seed must give a different sequence")
	}
	if !numberDiffers {
		t.Error("a retry of the same key must get an independent draw, or a 5xx would repeat forever")
	}
}

func TestChaos_RatesAreHonouredAndExclusive(t *testing.T) {
	rates := chaosRates{Seed: 3, Err5xx: 0.10, Throttle429: 0.05, Permanent: 0.20, DropAccepted: 0.15}
	c := newChaos(rates)
	const total = 40000
	counts := map[action]int{}
	for i := 0; i < total; i++ {
		counts[c.decide(ChannelEmail, fmt.Sprintf("k%d", i), 1).Action]++
	}
	want := map[action]float64{
		actionError5xx: 0.10, actionThrottle429: 0.05, actionRejectPermanent: 0.20,
		actionDropAfterAccept: 0.15, actionNone: 0.50,
	}
	for a, p := range want {
		got := float64(counts[a]) / total
		if math.Abs(got-p) > 0.01 {
			t.Errorf("action %q frequency %.3f, want %.2f ± 0.01", a, got, p)
		}
	}
}

func TestChaos_ZeroRatesNeverInject(t *testing.T) {
	c := newChaos(chaosRates{Seed: 9})
	for i := 0; i < 5000; i++ {
		if d := c.decide(ChannelSMS, fmt.Sprintf("k%d", i), 1); d.Action != actionNone || d.PreDelay != 0 {
			t.Fatalf("chaos is off but decided %+v", d)
		}
	}
}

func TestChaos_RateOneAlwaysInjects(t *testing.T) {
	c := newChaos(chaosRates{Seed: 9, Err5xx: 1})
	for i := 0; i < 2000; i++ {
		if c.decide(ChannelSMS, fmt.Sprintf("k%d", i), 1).Action != actionError5xx {
			t.Fatal("a rate of 1 must always inject")
		}
	}
}

func TestChaos_LatencyStaysInRange(t *testing.T) {
	c := newChaos(chaosRates{Seed: 4, LatencyMin: 10 * time.Millisecond, LatencyMax: 30 * time.Millisecond})
	distinct := map[time.Duration]bool{}
	for i := 0; i < 1000; i++ {
		d := c.decide(ChannelSMS, fmt.Sprintf("k%d", i), 1).PreDelay
		if d < 10*time.Millisecond || d >= 30*time.Millisecond {
			t.Fatalf("latency %v outside [10ms, 30ms)", d)
		}
		distinct[d] = true
	}
	if len(distinct) < 100 {
		t.Errorf("latency barely varies (%d distinct values)", len(distinct))
	}

	fixed := newChaos(chaosRates{LatencyMin: 5 * time.Millisecond, LatencyMax: 5 * time.Millisecond})
	if d := fixed.decide(ChannelSMS, "k", 1).PreDelay; d != 5*time.Millisecond {
		t.Errorf("min == max must be a fixed latency, got %v", d)
	}
}

func TestChaos_RulesMatchAndWinOverRates(t *testing.T) {
	c := newChaos(chaosRates{Seed: 1, Err5xx: 1}) // rates would answer 5xx for everything
	if _, err := c.addRule(rule{Match: ruleMatch{NthRequestForKey: 1, IdempotencyKey: "K"}, Action: actionDropAfterAccept, Delay: time.Second}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.addRule(rule{Match: ruleMatch{Channel: ChannelEmail}, Action: actionThrottle429}); err != nil {
		t.Fatal(err)
	}

	d := c.decide(ChannelSMS, "K", 1)
	if d.Action != actionDropAfterAccept || d.PostDelay != time.Second || d.PreDelay != 0 {
		t.Errorf("drop rule: %+v (its delay belongs after the commit)", d)
	}
	if got := c.decide(ChannelSMS, "K", 2).Action; got != actionError5xx {
		t.Errorf("request #2 does not match nth=1, rates apply: got %q", got)
	}
	if got := c.decide(ChannelSMS, "other", 1).Action; got != actionError5xx {
		t.Errorf("other key does not match: got %q", got)
	}
	if got := c.decide(ChannelEmail, "any", 7).Action; got != actionThrottle429 {
		t.Errorf("channel rule: got %q", got)
	}
}

func TestChaos_RuleDelayIsBeforeProcessingForPreAcceptActions(t *testing.T) {
	c := newChaos(chaosRates{})
	_, _ = c.addRule(rule{Match: ruleMatch{NthRequestForKey: 1}, Action: actionError5xx, Delay: 50 * time.Millisecond, Status: 502})
	d := c.decide(ChannelSMS, "k", 1)
	if d.Action != actionError5xx || d.Status != 502 || d.PreDelay != 50*time.Millisecond || d.PostDelay != 0 {
		t.Errorf("unexpected decision %+v", d)
	}
}

func TestChaos_AddRuleValidation(t *testing.T) {
	tests := []struct {
		name string
		r    rule
		ok   bool
	}{
		{"drop", rule{Action: actionDropAfterAccept}, true},
		{"5xx default status", rule{Action: actionError5xx}, true},
		{"5xx explicit status", rule{Action: actionError5xx, Status: 500}, true},
		{"5xx with 4xx status", rule{Action: actionError5xx, Status: 404}, false},
		{"429 with status", rule{Action: actionThrottle429, Status: 503}, false},
		{"unknown action", rule{Action: "explode"}, false},
		{"empty action", rule{}, false},
		{"negative delay", rule{Action: actionThrottle429, Delay: -time.Second}, false},
		{"negative nth", rule{Action: actionThrottle429, Match: ruleMatch{NthRequestForKey: -1}}, false},
		{"unknown channel", rule{Action: actionThrottle429, Match: ruleMatch{Channel: "fax"}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := newChaos(chaosRates{}).addRule(tt.r)
			if (err == nil) != tt.ok {
				t.Fatalf("err = %v, want ok=%v", err, tt.ok)
			}
			if tt.ok && got.ID != 1 {
				t.Errorf("rule id = %d", got.ID)
			}
		})
	}
}
