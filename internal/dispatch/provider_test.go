package dispatch

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"smartcampaigncomposer/internal/delivery"
)

func sms(id string) delivery.Delivery {
	enc := "GSM7"
	return delivery.Delivery{ID: id, Channel: "sms", Recipient: "+905551234567", Body: "Merhaba", SMSEncoding: &enc}
}

func TestProviderClient_SendsTheContractAndNoHash(t *testing.T) {
	var got struct {
		path, key, hash, ctype string
		body                   map[string]any
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.path, got.key, got.hash, got.ctype = r.URL.Path, r.Header.Get("Idempotency-Key"), r.Header.Get("X-Payload-Hash"), r.Header.Get("Content-Type")
		got.body = nil // decoding into a reused map would merge the previous request's keys
		_ = json.NewDecoder(r.Body).Decode(&got.body)
		_, _ = io.WriteString(w, `{"status":"accepted","channel":"sms","provider_message_id":"pm_1"}`)
	}))
	defer srv.Close()

	res := newProviderClient(srv.URL+"/", 2).send(context.Background(), sms("K1"))
	if res.Class != delivery.ClassSent || res.ProviderMessageID != "pm_1" {
		t.Fatalf("%+v", res)
	}
	if got.path != "/sms/send" || got.key != "K1" || got.hash != "" || got.ctype != "application/json" {
		t.Errorf("request %+v", got)
	}
	if len(got.body) != 3 || got.body["to"] != "+905551234567" || got.body["sms_encoding"] != "GSM7" || got.body["body"] != "Merhaba" {
		t.Errorf("sms body %v", got.body)
	}

	subj := "Konu"
	res = newProviderClient(srv.URL, 2).send(context.Background(), delivery.Delivery{ID: "K2", Channel: "email", Recipient: "a@example.com", Subject: &subj, Body: "B"})
	if res.Class != delivery.ClassSent || got.path != "/email/send" || len(got.body) != 3 || got.body["subject"] != "Konu" {
		t.Errorf("email: %+v %v", res, got.body)
	}
}

// net/http re-sends a request carrying an Idempotency-Key when a reused
// connection dies before the response. The client must not: every request
// has to go through the pacer and be counted as an attempt.
func TestProviderClient_DoesNotSilentlyResendOnADeadReusedConnection(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := requests.Add(1)
		if n == 1 {
			_, _ = io.WriteString(w, `{"provider_message_id":"pm_1"}`) // keep-alive connection established
			return
		}
		// Second request on the reused connection: drop it without a response.
		conn, _, err := http.NewResponseController(w).Hijack()
		if err == nil {
			_ = conn.Close()
		}
	}))
	defer srv.Close()

	c := newProviderClient(srv.URL, 2)
	if res := c.send(context.Background(), sms("A")); res.Class != delivery.ClassSent {
		t.Fatalf("first: %+v", res)
	}
	res := c.send(context.Background(), sms("B"))
	if res.Class != delivery.ClassAmbiguous {
		t.Errorf("dropped response must be ambiguous: %+v", res)
	}
	time.Sleep(50 * time.Millisecond)
	if n := requests.Load(); n != 2 {
		t.Errorf("server saw %d requests, want 2 (no transparent re-send)", n)
	}
}

func TestProviderClient_ConnectFailureIsRetryableTimeoutIsAmbiguous(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close() // nothing listens there now
	if res := newProviderClient("http://"+addr, 1).send(context.Background(), sms("A")); res.Class != delivery.ClassRetryable || res.ErrorCode != "connect_error" {
		t.Errorf("refused: %+v", res)
	}

	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	}))
	defer slow.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if res := newProviderClient(slow.URL, 1).send(ctx, sms("A")); res.Class != delivery.ClassAmbiguous || res.ErrorCode != "timeout" {
		t.Errorf("timeout: %+v", res)
	}
}

func TestApplicationNameFitsPostgresLimit(t *testing.T) {
	if got := ApplicationName("w1", "sms"); got != "scc-worker sms w1" {
		t.Errorf("got %q", got)
	}
	if got := ApplicationName(strings.Repeat("x", 100), "email"); len(got) != 63 {
		t.Errorf("len %d", len(got))
	}
}
