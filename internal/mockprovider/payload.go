package mockprovider

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"smartcampaigncomposer/internal/contact"
)

// Channel is a delivery channel. The values match the channel CHECK of the
// provider.idempotency_records table.
type Channel string

// Supported channels.
const (
	ChannelSMS   Channel = "sms"
	ChannelEmail Channel = "email"
)

// maxBodyBytes bounds a request body. An SMS or e-mail snapshot is far smaller.
const maxBodyBytes = 64 << 10

// Stable error codes of the JSON contract (docs/ARCHITECTURE.md §10).
const (
	CodeMissingKey       = "MISSING_IDEMPOTENCY_KEY"
	CodeInvalidRequest   = "INVALID_REQUEST"
	CodeInvalidRecipient = "INVALID_RECIPIENT"
	CodeInvalidSubject   = "INVALID_SUBJECT"
	CodeInvalidBody      = "INVALID_BODY"
	CodeInvalidEncoding  = "INVALID_SMS_ENCODING"
	CodeRejected         = "REJECTED_BY_PROVIDER"
	CodeKeyReused        = "IDEMPOTENCY_KEY_REUSED"
	CodeRateLimited      = "RATE_LIMITED"
	CodeUnavailable      = "PROVIDER_UNAVAILABLE"
	CodeInternal         = "INTERNAL_ERROR"
)

// rawRequest is the wire format of POST /sms/send and /email/send. Pointers
// distinguish a missing field (malformed request) from an empty one (a
// well-formed request the provider rejects permanently).
type rawRequest struct {
	To          *string `json:"to"`
	Subject     *string `json:"subject"`
	Body        *string `json:"body"`
	SMSEncoding *string `json:"sms_encoding"`
}

// rejection is a permanent, payload-level refusal. It is recorded, so a retry
// with the same key and payload gets the same answer.
type rejection struct {
	Code    string
	Message string
}

// parsed is a request that is well-formed enough to hash.
type parsed struct {
	Channel Channel
	To      string
	Subject *string // e-mail only
	Body    string
	// SMSEncoding is "GSM7" or "UCS2" for SMS, empty for e-mail.
	SMSEncoding string
	// Hash is the SHA-256 of the canonical payload, computed here and never
	// taken from the client.
	Hash string
	// Rejection is set when the payload is well-formed but unacceptable.
	Rejection *rejection
}

// canonical fixes field order and omits fields that do not apply to the
// channel, so JSON key order and whitespace in the request cannot influence
// the hash. encoding/json escapes strings deterministically.
type canonical struct {
	Channel     Channel `json:"channel"`
	To          string  `json:"to"`
	Subject     *string `json:"subject,omitempty"`
	Body        string  `json:"body"`
	SMSEncoding string  `json:"sms_encoding,omitempty"`
}

// parseRequest reads and validates a request body. A non-nil error means the
// request is malformed (HTTP 400, never recorded). Otherwise the result may
// still carry a Rejection (HTTP 400, recorded).
func parseRequest(ch Channel, body io.Reader) (*parsed, error) {
	data, err := io.ReadAll(io.LimitReader(body, maxBodyBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read body: %w", err)
	}
	if len(data) > maxBodyBytes {
		return nil, fmt.Errorf("body exceeds %d bytes", maxBodyBytes)
	}

	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var raw rawRequest
	if err := dec.Decode(&raw); err != nil {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("invalid JSON: trailing data after the request object")
	}

	if raw.To == nil || raw.Body == nil {
		return nil, errors.New(`fields "to" and "body" are required`)
	}
	p := &parsed{Channel: ch, To: *raw.To, Body: *raw.Body}

	switch ch {
	case ChannelSMS:
		if raw.Subject != nil {
			return nil, errors.New(`"subject" is not allowed for sms`)
		}
		if raw.SMSEncoding == nil {
			return nil, errors.New(`field "sms_encoding" is required for sms`)
		}
		p.SMSEncoding = *raw.SMSEncoding
	case ChannelEmail:
		if raw.SMSEncoding != nil {
			return nil, errors.New(`"sms_encoding" is not allowed for email`)
		}
		if raw.Subject == nil {
			return nil, errors.New(`field "subject" is required for email`)
		}
		p.Subject = raw.Subject
	default:
		return nil, fmt.Errorf("unknown channel %q", ch)
	}

	p.Rejection = validate(p)

	c := canonical{Channel: p.Channel, To: p.To, Subject: p.Subject, Body: p.Body, SMSEncoding: p.SMSEncoding}
	enc, err := json.Marshal(c)
	if err != nil {
		return nil, fmt.Errorf("canonicalise payload: %w", err)
	}
	sum := sha256.Sum256(enc)
	p.Hash = hex.EncodeToString(sum[:])
	return p, nil
}

// validate applies the permanent payload rules. It uses the same address
// patterns as the rest of the system (internal/contact), and requires the
// address to be exactly as it should be dialled or delivered: no padding.
func validate(p *parsed) *rejection {
	switch p.Channel {
	case ChannelSMS:
		if p.To != contact.Trim(p.To) || contact.Phone(p.To) != contact.AddressValid {
			return &rejection{CodeInvalidRecipient, "recipient is not an E.164 phone number"}
		}
		if p.SMSEncoding != "GSM7" && p.SMSEncoding != "UCS2" {
			return &rejection{CodeInvalidEncoding, `sms_encoding must be "GSM7" or "UCS2"`}
		}
	case ChannelEmail:
		if p.To != contact.Trim(p.To) || contact.Email(p.To) != contact.AddressValid {
			return &rejection{CodeInvalidRecipient, "recipient is not a valid e-mail address"}
		}
		if contact.Trim(*p.Subject) == "" {
			return &rejection{CodeInvalidSubject, "subject must not be empty"}
		}
	}
	if contact.Trim(p.Body) == "" {
		return &rejection{CodeInvalidBody, "body must not be empty"}
	}
	return nil
}
