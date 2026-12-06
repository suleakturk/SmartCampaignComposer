package campaign

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"smartcampaigncomposer/internal/audience"
	"smartcampaigncomposer/internal/content"
	"smartcampaigncomposer/internal/delivery"
	"smartcampaigncomposer/internal/segment"
)

// ApproveInput is the body of POST /campaigns/{id}/approve.
type ApproveInput struct {
	SegmentVersion int `json:"segment_version"`
	ContentVersion int `json:"content_version"`
}

// ApprovedAudience is the real bucket count of one channel at approval.
type ApprovedAudience struct {
	Matched int `json:"matched"`
	ChannelAudience
}

// ApproveResult is the response of a successful approval.
type ApproveResult struct {
	Status            string                      `json:"status"`
	Audience          map[string]ApprovedAudience `json:"audience"`
	DeliveriesCreated int                         `json:"deliveries_created"`
	// Replayed is true when the campaign was already approved with the same
	// versions and this call changed nothing.
	Replayed bool `json:"replayed"`
}

// maxViolationSamples bounds the violations listed in a rejection.
const maxViolationSamples = 10

// insertChunk is the number of deliveries per INSERT statement.
const insertChunk = 1000

// Approve is the approval transaction (ARCHITECTURE §6): it re-validates,
// renders and exactly validates every recipient's message, writes the
// delivery snapshot and moves the campaign to sending, all in one
// transaction. Any failure leaves no delivery behind.
//
// The transaction is REPEATABLE READ, so the bucket counts, the recipient
// lists and the rendered messages all see one consistent state of the data.
// A concurrent writer that makes the snapshot stale yields a serialization
// failure; the call is then repeated (a concurrent approval of the same
// campaign ends in the idempotent replay).
func (s *Service) Approve(ctx context.Context, id string, in ApproveInput) (ApproveResult, error) {
	for attempt := 1; ; attempt++ {
		res, err := s.approveOnce(ctx, id, in)
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "40001" && attempt < 4 {
			continue
		}
		return res, err
	}
}

func (s *Service) approveOnce(ctx context.Context, id string, in ApproveInput) (ApproveResult, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	if err != nil {
		return ApproveResult{}, fmt.Errorf("begin approval: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// 1. Lock the campaign and decide by its state.
	c, err := load(ctx, tx, id, true)
	if err != nil {
		return ApproveResult{}, err
	}
	switch c.Status {
	case StatusSending, StatusCompleted:
		if c.ApprovedSegmentVersion != nil && *c.ApprovedSegmentVersion == in.SegmentVersion &&
			c.ApprovedContentVersion != nil && *c.ApprovedContentVersion == in.ContentVersion {
			return s.replay(ctx, tx, c)
		}
		return ApproveResult{}, errf(CodeAlreadyApproved, map[string]any{
			"approved_segment_version": c.ApprovedSegmentVersion, "approved_content_version": c.ApprovedContentVersion,
		}, "campaign is already approved with different versions")
	case StatusCancelled:
		return ApproveResult{}, errf(CodeInvalidState, nil, "campaign is cancelled")
	case StatusContentReady:
	default:
		return ApproveResult{}, errf(CodeInvalidState, nil, "campaign is %s; it needs a segment and content first", c.Status)
	}
	if c.SegmentVersion != in.SegmentVersion || c.ContentVersion != in.ContentVersion {
		return ApproveResult{}, errf(CodeVersionMismatch, map[string]int{
			"current_segment_version": c.SegmentVersion, "current_content_version": c.ContentVersion,
		}, "the campaign changed: segment_version %d, content_version %d", c.SegmentVersion, c.ContentVersion)
	}

	// 2. Re-validate the stored definition on the server.
	node, err := parseSegment(c.Segment)
	if err != nil {
		return ApproveResult{}, err
	}
	cities, err := s.cities(ctx, tx)
	if err != nil {
		return ApproveResult{}, err
	}
	if issues := segment.Validate(node, citySet(cities)); len(issues) > 0 {
		return ApproveResult{}, errf(CodeValidationFailed, issues, "segment has %d problem(s)", len(issues))
	}
	maxLen, err := maxValueLens(ctx, tx, c)
	if err != nil {
		return ApproveResult{}, err
	}
	fields := contentFields{deref(c.SMSBody), deref(c.EmailSubject), deref(c.EmailBody)}
	if issues := validateContent(c, fields, maxLen); content.HasErrors(issues) {
		return ApproveResult{}, errf(CodeValidationFailed, issues, "content has %d problem(s)", len(issues))
	}

	// 3. and 4. Buckets, recipients, exact render and check of every one.
	now, err := dbNow(ctx, tx)
	if err != nil {
		return ApproveResult{}, err
	}
	breakdown, err := audience.Preview(ctx, tx, node, c.contentChannels(), now)
	if err != nil {
		return ApproveResult{}, fmt.Errorf("audience: %w", err)
	}
	batch, violations, err := renderAudience(ctx, tx, c, node, now)
	if err != nil {
		return ApproveResult{}, err
	}
	if len(violations) > 0 {
		samples := violations[:min(len(violations), maxViolationSamples)]
		return ApproveResult{}, errf(CodeRecipientLimit,
			map[string]any{"count": len(violations), "samples": samples},
			"%d recipient message(s) break a rule; nothing was approved", len(violations))
	}
	total := 0
	for _, ps := range batch {
		total += len(ps)
	}
	if total == 0 {
		return ApproveResult{}, errf(CodeEmptyAudience, nil, "no recipient is eligible on any channel")
	}

	// 5. The snapshot.
	created := 0
	for _, ch := range c.contentChannels() {
		n, err := insertDeliveries(ctx, tx, c.ID, batch[ch], now, now.Add(s.deadline))
		if err != nil {
			return ApproveResult{}, err
		}
		created += n
	}

	// 6. The campaign. This write must stay in this REPEATABLE READ
	// transaction: it is what makes a concurrent approval, edit or
	// cancellation end in 40001 even without the row lock taken in step 1
	// (the lock only decides who wins and avoids wasted work; see D-21).
	aud := map[string]ApprovedAudience{}
	for ch, n := range breakdown.Channels {
		aud[string(ch)] = ApprovedAudience{Matched: breakdown.Matched, ChannelAudience: ChannelAudience(n)}
	}
	audJSON, err := json.Marshal(aud)
	if err != nil {
		return ApproveResult{}, fmt.Errorf("encode audience: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE campaigns SET status = 'sending', approved_at = $2,
		       approved_segment_version = $3, approved_content_version = $4,
		       approved_content_hash = $5, audience_breakdown = $6, updated_at = $2
		WHERE id = $1`, c.ID, now, c.SegmentVersion, c.ContentVersion, contentHash(c, fields), audJSON); err != nil {
		return ApproveResult{}, fmt.Errorf("approve campaign: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return ApproveResult{}, fmt.Errorf("commit approval: %w", err)
	}
	s.logger.Info("campaign approved", "campaign_id", c.ID, "deliveries", created)
	return ApproveResult{Status: StatusSending, Audience: aud, DeliveriesCreated: created}, nil
}

// replay answers a repeated approval from what was stored.
func (s *Service) replay(ctx context.Context, q Querier, c Campaign) (ApproveResult, error) {
	res := ApproveResult{Status: c.Status, Audience: map[string]ApprovedAudience{}, Replayed: true}
	if err := json.Unmarshal(c.AudienceBreakdown, &res.Audience); err != nil {
		return ApproveResult{}, fmt.Errorf("stored audience is unreadable: %w", err)
	}
	if err := q.QueryRow(ctx, `SELECT count(*) FROM deliveries WHERE campaign_id = $1`, c.ID).Scan(&res.DeliveriesCreated); err != nil {
		return ApproveResult{}, fmt.Errorf("count deliveries: %w", err)
	}
	return res, nil
}

// contentHash identifies the approved content and channels.
func contentHash(c Campaign, f contentFields) string {
	h := sha256.New()
	for _, part := range []string{f.SMSBody, f.EmailSubject, f.EmailBody} {
		fmt.Fprintf(h, "%d:%s|", len(part), part)
	}
	for _, ch := range c.Channels {
		fmt.Fprintf(h, "%s,", ch)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// payloadHash is sha256(channel|recipient|subject|body) (ARCHITECTURE §4.5).
func payloadHash(p *prepared) string {
	sum := sha256.Sum256([]byte(p.Channel + "|" + p.Recipient + "|" + deref(p.Subject) + "|" + p.Body))
	return hex.EncodeToString(sum[:])
}

// PayloadHash computes the snapshot hash of a stored delivery; exported for
// the integrity test.
func PayloadHash(channel, recipient string, subject *string, body string) string {
	return payloadHash(&prepared{Channel: channel, Recipient: recipient, Subject: subject, Body: body})
}

// insertDeliveries writes one channel's snapshot in chunks and returns the
// number of rows inserted (a conflicting row, which cannot happen for a
// campaign that was never approved, is skipped).
func insertDeliveries(ctx context.Context, tx pgx.Tx, campaignID string, ps []*prepared, approvedAt, deadline time.Time) (int, error) {
	created := 0
	for start := 0; start < len(ps); start += insertChunk {
		chunk := ps[start:min(start+insertChunk, len(ps))]
		n := len(chunk)
		users := make([]int64, n)
		recipients := make([]string, n)
		subjects := make([]*string, n)
		bodies := make([]string, n)
		encodings := make([]*string, n)
		units := make([]*int, n)
		personal := make([]string, n)
		hashes := make([]string, n)
		for i, p := range chunk {
			users[i], recipients[i], subjects[i], bodies[i] = p.UserID, p.Recipient, p.Subject, p.Body
			encodings[i], units[i] = p.Encoding, p.Units
			b, err := json.Marshal(p.Personalized)
			if err != nil {
				return 0, fmt.Errorf("encode personalization: %w", err)
			}
			personal[i], hashes[i] = string(b), payloadHash(p)
		}
		tag, err := tx.Exec(ctx, `
			INSERT INTO deliveries (id, campaign_id, user_id, channel, recipient, subject, body,
			                        sms_encoding, sms_units, personalization, payload_hash,
			                        deadline_at, created_at, status, next_attempt_at, updated_at)
			SELECT gen_random_uuid(), $1, t.user_id, $2, t.recipient, t.subject, t.body,
			       t.encoding, t.units, t.personalization::jsonb, t.hash,
			       $3, $4, 'pending', $4, $4
			FROM unnest($5::bigint[], $6::text[], $7::text[], $8::text[], $9::text[], $10::int[], $11::text[], $12::text[])
			     AS t(user_id, recipient, subject, body, encoding, units, personalization, hash)
			ON CONFLICT (campaign_id, user_id, channel) DO NOTHING`,
			campaignID, string(channelOf(chunk)), deadline, approvedAt,
			users, recipients, subjects, bodies, encodings, units, personal, hashes)
		if err != nil {
			return 0, fmt.Errorf("insert deliveries: %w", err)
		}
		created += int(tag.RowsAffected())
	}
	return created, nil
}

func channelOf(ps []*prepared) content.Channel { return content.Channel(ps[0].Channel) }

// ── cancel ───────────────────────────────────────────────────────────────────

// Cancel cancels a sending campaign (ARCHITECTURE §7.6). Cancelling a
// cancelled campaign is a no-op that returns it.
func (s *Service) Cancel(ctx context.Context, id string) (Campaign, error) {
	c, err := load(ctx, s.pool, id, false)
	if err != nil {
		return Campaign{}, err
	}
	if c.Status == StatusCancelled {
		return c, nil
	}
	if c.Status != StatusSending {
		return Campaign{}, errf(CodeInvalidState, nil, "campaign is %s; only a sending campaign can be cancelled", c.Status)
	}
	done, err := delivery.CancelCampaign(ctx, s.pool, c.ID)
	if err != nil {
		return Campaign{}, err
	}
	c, err = load(ctx, s.pool, id, false)
	if err != nil {
		return Campaign{}, err
	}
	if !done && c.Status != StatusCancelled {
		return Campaign{}, errf(CodeInvalidState, nil, "campaign is %s; it finished before it could be cancelled", c.Status)
	}
	return c, nil
}
