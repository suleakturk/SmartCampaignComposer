// Package audience decides which of the users matched by a segment can
// actually be messaged on each channel (ARCHITECTURE §4.2; DECISIONS D-16).
//
// Every matched user falls into exactly one bucket per channel, checked in
// this order:
//
//	no_consent      no granted consent row for the channel
//	missing_address consent is granted, but the address is NULL or blank
//	invalid_address the address is present but not a valid phone / e-mail
//	eligible        none of the above
//
// The classification exists once, as the SQL expression built by bucketExpr.
// Preview (counts) and Recipients (the approval snapshot) both use it, so the
// number shown before approval and the number of deliveries created at
// approval are computed by the same rule. Classify is a Go reference of the
// same rule, used by tests to prove the SQL agrees with it.
package audience

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"smartcampaigncomposer/internal/contact"
	"smartcampaigncomposer/internal/content"
	"smartcampaigncomposer/internal/segment"
)

// Bucket is a user's eligibility state for one channel.
type Bucket string

const (
	NoConsent      Bucket = "no_consent"
	MissingAddress Bucket = "missing_address"
	InvalidAddress Bucket = "invalid_address"
	Eligible       Bucket = "eligible"
)

// Classify is the Go statement of the bucket rule. consentGranted is whether
// user_consents has a row with status 'granted' for the channel; address is
// the raw phone or e-mail value (empty for NULL).
func Classify(channel content.Channel, consentGranted bool, address string) Bucket {
	if !consentGranted {
		return NoConsent
	}
	var state contact.AddressState
	switch channel {
	case content.SMS:
		state = contact.Phone(address)
	default:
		state = contact.Email(address)
	}
	switch state {
	case contact.AddressMissing:
		return MissingAddress
	case contact.AddressInvalid:
		return InvalidAddress
	}
	return Eligible
}

// Counts is the bucket breakdown of one channel. The four buckets add up to
// the number of users the segment matched.
type Counts struct {
	Eligible       int `json:"eligible"`
	NoConsent      int `json:"no_consent"`
	MissingAddress int `json:"missing_address"`
	InvalidAddress int `json:"invalid_address"`
}

// Total is the sum of the four buckets.
func (c Counts) Total() int { return c.Eligible + c.NoConsent + c.MissingAddress + c.InvalidAddress }

// Breakdown is the audience of a segment over the requested channels.
type Breakdown struct {
	// Matched is the number of users the segment selects.
	Matched int `json:"matched"`
	// Channels holds the bucket counts for each requested channel.
	Channels map[content.Channel]Counts `json:"channels"`
	// ReachableAny counts users eligible on at least one requested channel.
	ReachableAny int `json:"reachable_any_channel"`
}

// Recipient is an eligible user with the data needed to render and send a
// message. Address is already trimmed; it is the value the delivery snapshot
// stores.
type Recipient struct {
	UserID    int64
	FirstName string
	LastName  string
	CityName  string // display name, e.g. "İstanbul"
	Address   string
}

// Values returns the template values for this recipient.
func (r Recipient) Values() content.Values {
	return content.Values{FirstName: r.FirstName, LastName: r.LastName, City: r.CityName}
}

// Querier is the part of pgx that audience needs. *pgxpool.Pool, pgx.Tx and
// *pgx.Conn all satisfy it, so callers choose the transaction.
type Querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// channelInfo describes how a channel maps onto the schema.
type channelInfo struct {
	addrColumn string // column of users
	pattern    string // validity regex, passed as a parameter
}

func infoFor(ch content.Channel) (channelInfo, error) {
	switch ch {
	case content.SMS:
		return channelInfo{addrColumn: "phone", pattern: contact.PhonePattern}, nil
	case content.Email:
		return channelInfo{addrColumn: "email", pattern: contact.EmailPattern}, nil
	}
	return channelInfo{}, fmt.Errorf("audience: unknown channel %q", ch)
}

// builder collects the SQL parameters of one query. It starts after the
// segment's own parameters.
type builder struct {
	next int
	args []any
}

func (b *builder) param(v any) string {
	p := fmt.Sprintf("$%d", b.next)
	b.next++
	b.args = append(b.args, v)
	return p
}

// bucketExpr is the single SQL definition of the bucket rule. consent is the
// alias of the user_consents row for the channel (LEFT JOINed, so a missing
// row yields NULL status), addr the address column. The whitespace cutset
// makes btrim trim exactly what Go's strings.TrimSpace trims.
func bucketExpr(consent, addr, patternParam, cutsetParam string) string {
	trimmed := "btrim(" + addr + ", " + cutsetParam + "::text)"
	return "CASE" +
		" WHEN " + consent + ".status IS DISTINCT FROM 'granted' THEN 'no_consent'" +
		" WHEN coalesce(" + trimmed + ", '') = '' THEN 'missing_address'" +
		" WHEN " + trimmed + " !~ " + patternParam + "::text THEN 'invalid_address'" +
		" ELSE 'eligible' END"
}

func consentAlias(ch content.Channel) string { return "c_" + string(ch) }

// channelJoins joins one user_consents row per channel onto users (alias u).
func channelJoins(channels []content.Channel) string {
	var sb strings.Builder
	for _, ch := range channels {
		// ch is a validated Channel constant, never user input.
		fmt.Fprintf(&sb, " LEFT JOIN user_consents %[1]s ON %[1]s.user_id = u.id AND %[1]s.channel = '%[2]s'",
			consentAlias(ch), ch)
	}
	return sb.String()
}

func checkChannels(channels []content.Channel) error {
	if len(channels) == 0 {
		return errors.New("audience: at least one channel is required")
	}
	seen := map[content.Channel]bool{}
	for _, ch := range channels {
		if _, err := infoFor(ch); err != nil {
			return err
		}
		if seen[ch] {
			return fmt.Errorf("audience: channel %q listed twice", ch)
		}
		seen[ch] = true
	}
	return nil
}

// Preview counts the users a segment matches and splits them into buckets
// for each channel. now is the reference time for within_days windows; use
// the same value for preview and approval of one campaign.
func Preview(ctx context.Context, q Querier, seg segment.Node, channels []content.Channel, now time.Time) (Breakdown, error) {
	if err := checkChannels(channels); err != nil {
		return Breakdown{}, err
	}
	frag, err := segment.Compile(seg, segment.CompileOptions{Now: now})
	if err != nil {
		return Breakdown{}, err
	}
	b := &builder{next: frag.NextParam, args: frag.Args}
	cutset := b.param(contact.TrimCutset)

	// One bucket expression per channel, evaluated once per user in a
	// LATERAL subquery; the outer query only counts.
	var (
		lateral []string
		counts  []string
		order   [][2]string // channel, bucket for each selected count column
	)
	for _, ch := range channels {
		info, _ := infoFor(ch)
		expr := bucketExpr(consentAlias(ch), "u."+info.addrColumn, b.param(info.pattern), cutset)
		lateral = append(lateral, expr+" AS "+string(ch))
		for _, bk := range []Bucket{Eligible, NoConsent, MissingAddress, InvalidAddress} {
			counts = append(counts, fmt.Sprintf("count(*) FILTER (WHERE b.%s = '%s')", ch, bk))
			order = append(order, [2]string{string(ch), string(bk)})
		}
	}
	var anyEligible []string
	for _, ch := range channels {
		anyEligible = append(anyEligible, fmt.Sprintf("b.%s = 'eligible'", ch))
	}

	sql := "SELECT count(*), count(*) FILTER (WHERE " + strings.Join(anyEligible, " OR ") + "), " +
		strings.Join(counts, ", ") +
		" FROM users u" + channelJoins(channels) +
		" CROSS JOIN LATERAL (SELECT " + strings.Join(lateral, ", ") + ") b" +
		" WHERE " + frag.SQL

	dest := make([]int, 2+len(counts))
	ptrs := make([]any, len(dest))
	for i := range dest {
		ptrs[i] = &dest[i]
	}
	if err := q.QueryRow(ctx, sql, b.args...).Scan(ptrs...); err != nil {
		return Breakdown{}, fmt.Errorf("audience preview: %w", err)
	}

	out := Breakdown{Matched: dest[0], ReachableAny: dest[1], Channels: map[content.Channel]Counts{}}
	for i, key := range order {
		c := out.Channels[content.Channel(key[0])]
		n := dest[2+i]
		switch Bucket(key[1]) {
		case Eligible:
			c.Eligible = n
		case NoConsent:
			c.NoConsent = n
		case MissingAddress:
			c.MissingAddress = n
		case InvalidAddress:
			c.InvalidAddress = n
		}
		out.Channels[content.Channel(key[0])] = c
	}
	return out, nil
}

// Recipients returns the eligible users of one channel, ordered by user id.
// This is the list the approval transaction turns into deliveries; it applies
// the same bucket rule as Preview. The whole list is held in memory, which is
// fine for thousands of recipients but not for millions (ARCHITECTURE §6).
func Recipients(ctx context.Context, q Querier, seg segment.Node, channel content.Channel, now time.Time) ([]Recipient, error) {
	info, err := infoFor(channel)
	if err != nil {
		return nil, err
	}
	frag, err := segment.Compile(seg, segment.CompileOptions{Now: now})
	if err != nil {
		return nil, err
	}
	b := &builder{next: frag.NextParam, args: frag.Args}
	cutset := b.param(contact.TrimCutset)
	pattern := b.param(info.pattern)

	sql := "SELECT u.id, u.first_name, u.last_name, ci.name, btrim(u." + info.addrColumn + ", " + cutset + "::text)" +
		" FROM users u JOIN cities ci ON ci.code = u.city_code" + channelJoins([]content.Channel{channel}) +
		" WHERE (" + frag.SQL + ") AND (" + bucketExpr(consentAlias(channel), "u."+info.addrColumn, pattern, cutset) + ") = 'eligible'" +
		" ORDER BY u.id"

	rows, err := q.Query(ctx, sql, b.args...)
	if err != nil {
		return nil, fmt.Errorf("audience recipients: %w", err)
	}
	defer rows.Close()
	var out []Recipient
	for rows.Next() {
		var r Recipient
		if err := rows.Scan(&r.UserID, &r.FirstName, &r.LastName, &r.CityName, &r.Address); err != nil {
			return nil, fmt.Errorf("audience recipients: %w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("audience recipients: %w", err)
	}
	return out, nil
}
