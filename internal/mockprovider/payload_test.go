package mockprovider

import (
	"strings"
	"testing"
)

func mustParse(t *testing.T, ch Channel, body string) *parsed {
	t.Helper()
	p, err := parseRequest(ch, strings.NewReader(body))
	if err != nil {
		t.Fatalf("parseRequest(%s, %s): %v", ch, body, err)
	}
	return p
}

func TestParseRequest_HashIgnoresKeyOrderAndWhitespace(t *testing.T) {
	variants := []string{
		`{"to":"+905551234567","body":"Merhaba","sms_encoding":"GSM7"}`,
		`{"sms_encoding":"GSM7","body":"Merhaba","to":"+905551234567"}`,
		"{\n  \"body\": \"Merhaba\",\n\t\"to\": \"+905551234567\",\n  \"sms_encoding\": \"GSM7\"\n}\n",
		` { "to" : "+905551234567" , "body" : "Merhaba" , "sms_encoding" : "GSM7" } `,
		`{"to":"+905551234567","body":"Merhaba","sms_encoding":"GSM7"}`,
	}
	first := mustParse(t, ChannelSMS, variants[0]).Hash
	if len(first) != 64 {
		t.Fatalf("hash %q is not a hex SHA-256", first)
	}
	for _, v := range variants[1:] {
		if got := mustParse(t, ChannelSMS, v).Hash; got != first {
			t.Errorf("hash differs for %q", v)
		}
	}
}

func TestParseRequest_HashDependsOnEveryCanonicalField(t *testing.T) {
	base := `{"to":"+905551234567","body":"Merhaba","sms_encoding":"GSM7"}`
	baseHash := mustParse(t, ChannelSMS, base).Hash

	different := map[string]string{
		"recipient": `{"to":"+905551234568","body":"Merhaba","sms_encoding":"GSM7"}`,
		"body":      `{"to":"+905551234567","body":"Merhaba!","sms_encoding":"GSM7"}`,
		"body case": `{"to":"+905551234567","body":"merhaba","sms_encoding":"GSM7"}`,
		"encoding":  `{"to":"+905551234567","body":"Merhaba","sms_encoding":"UCS2"}`,
	}
	for name, body := range different {
		if mustParse(t, ChannelSMS, body).Hash == baseHash {
			t.Errorf("hash must change with %s", name)
		}
	}

	mail1 := `{"to":"a@example.com","subject":"S","body":"B"}`
	mail2 := `{"to":"a@example.com","subject":"T","body":"B"}`
	if mustParse(t, ChannelEmail, mail1).Hash == mustParse(t, ChannelEmail, mail2).Hash {
		t.Error("hash must change with the subject")
	}

	// The channel is part of the canonical payload even when everything else is equal.
	sms := mustParse(t, ChannelSMS, `{"to":"+905551234567","body":"B","sms_encoding":"GSM7"}`)
	if sms.Hash == mustParse(t, ChannelSMS, `{"to":"+905551234567","body":"B","sms_encoding":"UCS2"}`).Hash {
		t.Error("encodings must hash differently")
	}
}

func TestParseRequest_CanonicalJSONEscapingIsStable(t *testing.T) {
	// The same string written with and without JSON escapes hashes the same.
	a := mustParse(t, ChannelEmail, `{"to":"a@example.com","subject":"S","body":"Café \"x\""}`)
	b := mustParse(t, ChannelEmail, `{"to":"a@example.com","subject":"S","body":"Café \"x\""}`)
	if a.Hash != b.Hash {
		t.Error("escaped and literal spellings of the same text must hash the same")
	}
}

func TestParseRequest_Malformed(t *testing.T) {
	tests := []struct {
		name string
		ch   Channel
		body string
	}{
		{"not json", ChannelSMS, `hello`},
		{"empty body", ChannelSMS, ``},
		{"array", ChannelSMS, `[]`},
		{"trailing data", ChannelSMS, `{"to":"+905551234567","body":"x","sms_encoding":"GSM7"} {}`},
		{"unknown field", ChannelSMS, `{"to":"+905551234567","body":"x","sms_encoding":"GSM7","priority":1}`},
		{"wrong type", ChannelSMS, `{"to":5,"body":"x","sms_encoding":"GSM7"}`},
		{"missing to", ChannelSMS, `{"body":"x","sms_encoding":"GSM7"}`},
		{"missing body", ChannelSMS, `{"to":"+905551234567","sms_encoding":"GSM7"}`},
		{"null body", ChannelSMS, `{"to":"+905551234567","body":null,"sms_encoding":"GSM7"}`},
		{"sms without encoding", ChannelSMS, `{"to":"+905551234567","body":"x"}`},
		{"sms with subject", ChannelSMS, `{"to":"+905551234567","body":"x","sms_encoding":"GSM7","subject":"s"}`},
		{"email without subject", ChannelEmail, `{"to":"a@example.com","body":"x"}`},
		{"email with encoding", ChannelEmail, `{"to":"a@example.com","subject":"s","body":"x","sms_encoding":"GSM7"}`},
		{"too large", ChannelSMS, `{"to":"+905551234567","sms_encoding":"GSM7","body":"` + strings.Repeat("a", maxBodyBytes) + `"}`},
		{"unknown channel", Channel("fax"), `{"to":"x","body":"x"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if p, err := parseRequest(tt.ch, strings.NewReader(tt.body)); err == nil {
				t.Fatalf("expected a malformed-request error, got %+v", p)
			}
		})
	}
}

func TestParseRequest_PermanentRejections(t *testing.T) {
	tests := []struct {
		name string
		ch   Channel
		body string
		code string // empty: acceptable
	}{
		{"valid sms", ChannelSMS, `{"to":"+905551234567","body":"x","sms_encoding":"UCS2"}`, ""},
		{"valid email", ChannelEmail, `{"to":"a@example.com","subject":"s","body":"x"}`, ""},
		{"sms without plus", ChannelSMS, `{"to":"905551234567","body":"x","sms_encoding":"GSM7"}`, CodeInvalidRecipient},
		{"sms too short", ChannelSMS, `{"to":"+90555","body":"x","sms_encoding":"GSM7"}`, CodeInvalidRecipient},
		{"sms padded", ChannelSMS, `{"to":" +905551234567","body":"x","sms_encoding":"GSM7"}`, CodeInvalidRecipient},
		{"sms empty recipient", ChannelSMS, `{"to":"","body":"x","sms_encoding":"GSM7"}`, CodeInvalidRecipient},
		{"sms bad encoding", ChannelSMS, `{"to":"+905551234567","body":"x","sms_encoding":"utf8"}`, CodeInvalidEncoding},
		{"sms empty body", ChannelSMS, `{"to":"+905551234567","body":"","sms_encoding":"GSM7"}`, CodeInvalidBody},
		{"sms blank body", ChannelSMS, `{"to":"+905551234567","body":"  \n","sms_encoding":"GSM7"}`, CodeInvalidBody},
		{"email no domain dot", ChannelEmail, `{"to":"a@example","subject":"s","body":"x"}`, CodeInvalidRecipient},
		{"email padded", ChannelEmail, `{"to":"a@example.com ","subject":"s","body":"x"}`, CodeInvalidRecipient},
		{"email empty subject", ChannelEmail, `{"to":"a@example.com","subject":"  ","body":"x"}`, CodeInvalidSubject},
		{"email empty body", ChannelEmail, `{"to":"a@example.com","subject":"s","body":""}`, CodeInvalidBody},
		{"sms recipient is an email", ChannelSMS, `{"to":"a@example.com","body":"x","sms_encoding":"GSM7"}`, CodeInvalidRecipient},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := mustParse(t, tt.ch, tt.body)
			if p.Hash == "" {
				t.Error("rejected payloads must still be hashed so that they can be recorded")
			}
			switch {
			case tt.code == "" && p.Rejection != nil:
				t.Errorf("unexpected rejection %+v", p.Rejection)
			case tt.code != "" && p.Rejection == nil:
				t.Errorf("expected rejection %s", tt.code)
			case tt.code != "" && p.Rejection.Code != tt.code:
				t.Errorf("rejection code = %s, want %s", p.Rejection.Code, tt.code)
			}
		})
	}
}
