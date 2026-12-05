package mockprovider

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"
)

// action is what chaos does to one request.
type action string

const (
	actionNone            action = ""
	actionError5xx        action = "error_5xx"
	actionThrottle429     action = "throttle_429"
	actionRejectPermanent action = "reject_permanent"
	actionDropAfterAccept action = "drop_after_accept"
)

// decision is the chaos outcome for one request.
type decision struct {
	Action action
	// PreDelay is waited before the request is processed. Together with a
	// 5xx or 429 it models a slow failing provider.
	PreDelay time.Duration
	// PostDelay is waited after the commit and before the connection is cut
	// (drop_after_accept only).
	PostDelay time.Duration
	// Status is the HTTP status of error_5xx.
	Status int
}

// chaosRates configures the probabilistic part of chaos.
type chaosRates struct {
	Seed         int64
	Err5xx       float64
	Throttle429  float64
	Permanent    float64
	DropAccepted float64
	LatencyMin   time.Duration
	LatencyMax   time.Duration
}

// ruleMatch selects requests. Zero fields match everything.
type ruleMatch struct {
	Channel        Channel `json:"channel,omitempty"`
	IdempotencyKey string  `json:"idempotency_key,omitempty"`
	// NthRequestForKey counts requests that carry the same idempotency key,
	// starting at 1 and counting every request that reached the handler with
	// a well-formed payload, replays and window rejections included.
	NthRequestForKey int `json:"nth_request_for_key,omitempty"`
}

// rule is a deterministic chaos rule loaded through the admin API. The first
// matching rule wins over the probabilistic rates.
type rule struct {
	ID     int           `json:"id"`
	Match  ruleMatch     `json:"match"`
	Action action        `json:"action"`
	Delay  time.Duration `json:"-"`
	Status int           `json:"status,omitempty"`
}

// chaos decides per request. Rate-based decisions are a pure function of
// (seed, idempotency key, per-key request number), not of a shared random
// stream, so they do not depend on how concurrent requests interleave.
type chaos struct {
	rates chaosRates

	mu     sync.Mutex
	rules  []rule
	nextID int
}

func newChaos(r chaosRates) *chaos { return &chaos{rates: r, nextID: 1} }

// addRule validates and stores a rule.
func (c *chaos) addRule(r rule) (rule, error) {
	switch r.Action {
	case actionError5xx:
		if r.Status == 0 {
			r.Status = 503
		}
		if r.Status < 500 || r.Status > 599 {
			return rule{}, errors.New("status must be 5xx for error_5xx")
		}
	case actionThrottle429, actionRejectPermanent, actionDropAfterAccept:
		if r.Status != 0 {
			return rule{}, fmt.Errorf("status is only allowed for %s", actionError5xx)
		}
	default:
		return rule{}, fmt.Errorf("unknown action %q", r.Action)
	}
	if r.Delay < 0 {
		return rule{}, errors.New("delay must not be negative")
	}
	if r.Match.NthRequestForKey < 0 {
		return rule{}, errors.New("nth_request_for_key must not be negative")
	}
	if r.Match.Channel != "" && r.Match.Channel != ChannelSMS && r.Match.Channel != ChannelEmail {
		return rule{}, fmt.Errorf("unknown channel %q", r.Match.Channel)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	r.ID = c.nextID
	c.nextID++
	c.rules = append(c.rules, r)
	return r, nil
}

func (c *chaos) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rules = nil
	c.nextID = 1
}

// decide returns the chaos outcome of the n-th request for key.
func (c *chaos) decide(ch Channel, key string, n int) decision {
	c.mu.Lock()
	for _, r := range c.rules {
		if r.Match.Channel != "" && r.Match.Channel != ch {
			continue
		}
		if r.Match.IdempotencyKey != "" && r.Match.IdempotencyKey != key {
			continue
		}
		if r.Match.NthRequestForKey != 0 && r.Match.NthRequestForKey != n {
			continue
		}
		c.mu.Unlock()
		d := decision{Action: r.Action, Status: r.Status}
		if r.Action == actionDropAfterAccept {
			d.PostDelay = r.Delay
		} else {
			d.PreDelay = r.Delay
		}
		return d
	}
	c.mu.Unlock()

	u, v := c.draw(key, n)
	d := decision{Status: 503}
	if span := c.rates.LatencyMax - c.rates.LatencyMin; span > 0 {
		d.PreDelay = c.rates.LatencyMin + time.Duration(v*float64(span))
	} else {
		d.PreDelay = c.rates.LatencyMin
	}
	edge := c.rates.Err5xx
	switch {
	case u < edge:
		d.Action = actionError5xx
	case u < edge+c.rates.Throttle429:
		d.Action = actionThrottle429
	case u < edge+c.rates.Throttle429+c.rates.Permanent:
		d.Action = actionRejectPermanent
	case u < edge+c.rates.Throttle429+c.rates.Permanent+c.rates.DropAccepted:
		d.Action = actionDropAfterAccept
	}
	return d
}

// draw returns two independent uniform numbers in [0, 1) derived from the
// seed, the key and the request number.
func (c *chaos) draw(key string, n int) (u, v float64) {
	sum := sha256.Sum256([]byte(strconv.FormatInt(c.rates.Seed, 10) + "|" + key + "|" + strconv.Itoa(n)))
	const scale = 1 << 53
	u = float64(binary.BigEndian.Uint64(sum[0:8])>>11) / scale
	v = float64(binary.BigEndian.Uint64(sum[8:16])>>11) / scale
	return u, v
}
