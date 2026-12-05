package dispatch

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"smartcampaigncomposer/internal/delivery"
)

const maxResponseBytes = 64 << 10

// providerClient sends one attempt to the provider. It sends the
// Idempotency-Key (the delivery id) and the snapshot payload, never a hash:
// the provider computes its own (ARCHITECTURE §7.8).
type providerClient struct {
	baseURL string
	http    interface {
		Do(*http.Request) (*http.Response, error)
	}
	now func() time.Time
}

func newProviderClient(baseURL string, concurrency int) *providerClient {
	return &providerClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		http: &http.Client{Transport: &http.Transport{
			MaxIdleConns:        concurrency,
			MaxIdleConnsPerHost: concurrency,
			IdleConnTimeout:     90 * time.Second,
		}},
		now: time.Now,
	}
}

type sendRequest struct {
	To          string  `json:"to"`
	Subject     *string `json:"subject,omitempty"`
	Body        string  `json:"body"`
	SMSEncoding *string `json:"sms_encoding,omitempty"`
}

// prepare builds the request for one attempt: everything that can be done
// before the start gate, so the gate is followed by nothing but the request
// itself. The request carries no context yet; do attaches the send timeout.
func (c *providerClient) prepare(d delivery.Delivery) (*http.Request, error) {
	payload, err := json.Marshal(sendRequest{To: d.Recipient, Subject: d.Subject, Body: d.Body, SMSEncoding: d.SMSEncoding})
	if err != nil {
		return nil, fmt.Errorf("encode payload: %w", err)
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost,
		fmt.Sprintf("%s/%s/send", c.baseURL, d.Channel), bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	// net/http silently re-sends a request that carries an Idempotency-Key
	// when a reused connection dies before the response. That second request
	// would bypass the pacer and the gate and not be counted in attempt_count,
	// breaking provider_requests <= attempt_count. Without GetBody it is never
	// re-sent.
	req.GetBody = nil
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", d.ID)
	return req, nil
}

// do performs a prepared request under ctx and classifies the outcome.
func (c *providerClient) do(ctx context.Context, req *http.Request) delivery.Result {
	start := time.Now()
	resp, err := c.http.Do(req.WithContext(ctx))
	if err != nil {
		r := delivery.ClassifyError(err)
		r.Latency = time.Since(start)
		return r
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		// Status arrived but the body did not: for a 2xx we cannot know the
		// message id, so this is as ambiguous as a lost response.
		r := delivery.ClassifyError(err)
		r.HTTPStatus, r.Latency = resp.StatusCode, time.Since(start)
		return r
	}
	r := delivery.ClassifyResponse(resp.StatusCode, resp.Header, body, c.now())
	r.Latency = time.Since(start)
	return r
}

// send prepares and performs one attempt (tests and simple callers).
func (c *providerClient) send(ctx context.Context, d delivery.Delivery) delivery.Result {
	req, err := c.prepare(d)
	if err != nil {
		return delivery.Result{Class: delivery.ClassRetryable, ErrorCode: "encode_error", Error: err.Error()}
	}
	return c.do(ctx, req)
}
