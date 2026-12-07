package campaign

import (
	"context"
	"fmt"
	"slices"
	"time"
)

// Delivery statuses and final reasons (the CHECK lists of the schema).
var (
	deliveryStatuses = []string{"pending", "leased", "in_flight", "retry_scheduled", "sent", "failed", "skipped", "cancelled"}
	finalReasons     = []string{
		"sent", "rejected", "consent_revoked", "campaign_cancelled", "cancelled_outcome_unknown",
		"attempts_exhausted", "throttle_exhausted", "retries_exhausted", "retry_deadline_exceeded",
	}
	nonTerminal = []string{"pending", "leased", "in_flight", "retry_scheduled"}
)

// StatusCounts is the number of deliveries per status.
type StatusCounts struct {
	Total    int            `json:"total"`
	ByStatus map[string]int `json:"by_status"`
}

func newStatusCounts() StatusCounts {
	m := make(map[string]int, len(deliveryStatuses))
	for _, st := range deliveryStatuses {
		m[st] = 0
	}
	return StatusCounts{ByStatus: m}
}

// Throughput is the recent send rate of one channel.
type Throughput struct {
	SentLastMinute   int     `json:"sent_last_minute"`
	PerSecondLast10s float64 `json:"per_second_last_10s"`
}

// Stats is the response of GET /campaigns/{id}/stats and the payload of the
// `stats` SSE event.
type Stats struct {
	CampaignID string                  `json:"campaign_id"`
	Status     string                  `json:"status"`
	Channels   map[string]StatusCounts `json:"channels"`
	Totals     StatusCounts            `json:"totals"`
	// FailedByReason, SkippedByReason and CancelledByReason split the terminal
	// failures; a retry_deadline_exceeded failure is a deadline, not a
	// rejection (ARCHITECTURE §7.7.1).
	FailedByReason    map[string]int `json:"failed_by_reason"`
	SkippedByReason   map[string]int `json:"skipped_by_reason"`
	CancelledByReason map[string]int `json:"cancelled_by_reason"`
	// DeadlineNeverAttempted is the part of retry_deadline_exceeded whose
	// message was never attempted at all (attempt_count = 0).
	DeadlineNeverAttempted int `json:"deadline_never_attempted"`
	// InProgress is the number of non-terminal deliveries.
	InProgress int                   `json:"in_progress"`
	Throughput map[string]Throughput `json:"throughput"`
	// Finished is true when nothing more will change: no non-terminal
	// delivery is left and the campaign is completed or cancelled.
	Finished bool      `json:"finished"`
	At       time.Time `json:"at"`
}

// Stats returns the live counters of a campaign.
func (s *Service) Stats(ctx context.Context, id string) (Stats, error) {
	c, err := load(ctx, s.pool, id, false)
	if err != nil {
		return Stats{}, err
	}
	st := Stats{
		CampaignID: c.ID, Status: c.Status,
		Channels: map[string]StatusCounts{}, Totals: newStatusCounts(),
		FailedByReason: zeroed(finalReasonsOf("failed")), SkippedByReason: zeroed(finalReasonsOf("skipped")),
		CancelledByReason: zeroed(finalReasonsOf("cancelled")),
		Throughput:        map[string]Throughput{},
	}
	for _, ch := range c.Channels {
		st.Channels[ch] = newStatusCounts()
		st.Throughput[ch] = Throughput{}
	}

	rows, err := s.pool.Query(ctx, `
		SELECT channel, status, coalesce(final_reason, ''), count(*), count(*) FILTER (WHERE attempt_count = 0)
		FROM deliveries WHERE campaign_id = $1 GROUP BY 1, 2, 3`, c.ID)
	if err != nil {
		return Stats{}, fmt.Errorf("stats: %w", err)
	}
	for rows.Next() {
		var ch, status, reason string
		var n, neverAttempted int
		if err := rows.Scan(&ch, &status, &reason, &n, &neverAttempted); err != nil {
			rows.Close()
			return Stats{}, fmt.Errorf("stats: %w", err)
		}
		cc, ok := st.Channels[ch]
		if !ok {
			cc = newStatusCounts()
		}
		cc.Total += n
		cc.ByStatus[status] += n
		st.Channels[ch] = cc
		st.Totals.Total += n
		st.Totals.ByStatus[status] += n
		switch status {
		case "failed":
			st.FailedByReason[reason] += n
			if reason == "retry_deadline_exceeded" {
				st.DeadlineNeverAttempted += neverAttempted
			}
		case "skipped":
			st.SkippedByReason[reason] += n
		case "cancelled":
			st.CancelledByReason[reason] += n
		}
		if slices.Contains(nonTerminal, status) {
			st.InProgress += n
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return Stats{}, fmt.Errorf("stats: %w", err)
	}

	trows, err := s.pool.Query(ctx, `
		SELECT channel, count(*) FILTER (WHERE sent_at > now() - interval '60 seconds'),
		       count(*) FILTER (WHERE sent_at > now() - interval '10 seconds')
		FROM deliveries WHERE campaign_id = $1 AND status = 'sent' GROUP BY 1`, c.ID)
	if err != nil {
		return Stats{}, fmt.Errorf("stats throughput: %w", err)
	}
	defer trows.Close()
	for trows.Next() {
		var ch string
		var minute, ten int
		if err := trows.Scan(&ch, &minute, &ten); err != nil {
			return Stats{}, fmt.Errorf("stats throughput: %w", err)
		}
		st.Throughput[ch] = Throughput{SentLastMinute: minute, PerSecondLast10s: float64(ten) / 10}
	}
	if err := trows.Err(); err != nil {
		return Stats{}, fmt.Errorf("stats throughput: %w", err)
	}
	st.Finished = st.InProgress == 0 && (c.Status == StatusCompleted || c.Status == StatusCancelled)
	st.At = time.Now().UTC()
	return st, nil
}

// finalReasonsOf lists the reasons a terminal status can carry.
func finalReasonsOf(status string) []string {
	switch status {
	case "failed":
		return []string{"rejected", "attempts_exhausted", "throttle_exhausted", "retries_exhausted", "retry_deadline_exceeded"}
	case "skipped":
		return []string{"consent_revoked"}
	case "cancelled":
		return []string{"campaign_cancelled", "cancelled_outcome_unknown"}
	}
	return nil
}

func zeroed(keys []string) map[string]int {
	m := make(map[string]int, len(keys))
	for _, k := range keys {
		m[k] = 0
	}
	return m
}

// ── delivery list ────────────────────────────────────────────────────────────

// DeliveryFilter selects deliveries of one campaign.
type DeliveryFilter struct {
	Status      string
	Channel     string
	FinalReason string
	Cursor      string // id of the last item of the previous page
	Limit       int
}

// DeliveryItem is one row of the delivery list. The message body is not
// included; it is large and already known from the campaign.
type DeliveryItem struct {
	ID            string     `json:"id"`
	UserID        int64      `json:"user_id"`
	Channel       string     `json:"channel"`
	Recipient     string     `json:"recipient"`
	Status        string     `json:"status"`
	FinalReason   *string    `json:"final_reason"`
	AttemptCount  int        `json:"attempt_count"`
	ErrorCount    int        `json:"error_count"`
	ThrottleCount int        `json:"throttle_count"`
	LastErrorCode *string    `json:"last_error_code"`
	SentAt        *time.Time `json:"sent_at"`
	NextAttemptAt time.Time  `json:"next_attempt_at"`
	DeadlineAt    time.Time  `json:"deadline_at"`
}

// DeliveryPage is a page of deliveries.
type DeliveryPage struct {
	Items      []DeliveryItem `json:"items"`
	NextCursor string         `json:"next_cursor"`
}

// Deliveries lists a campaign's deliveries ordered by id, with keyset paging.
func (s *Service) Deliveries(ctx context.Context, id string, f DeliveryFilter) (DeliveryPage, error) {
	if _, err := load(ctx, s.pool, id, false); err != nil {
		return DeliveryPage{}, err
	}
	if f.Status != "" && !slices.Contains(deliveryStatuses, f.Status) {
		return DeliveryPage{}, errf(CodeBadRequest, nil, "bilinmeyen durum %q", f.Status)
	}
	if f.Channel != "" && f.Channel != "sms" && f.Channel != "email" {
		return DeliveryPage{}, errf(CodeBadRequest, nil, "bilinmeyen kanal %q", f.Channel)
	}
	if f.FinalReason != "" && !slices.Contains(finalReasons, f.FinalReason) {
		return DeliveryPage{}, errf(CodeBadRequest, nil, "bilinmeyen final_reason %q", f.FinalReason)
	}
	if f.Cursor != "" && !validUUID(f.Cursor) {
		return DeliveryPage{}, errf(CodeBadRequest, nil, "geçersiz imleç")
	}
	limit := f.Limit
	if limit < 1 || limit > 200 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, user_id, channel, recipient, status, final_reason, attempt_count, error_count,
		       throttle_count, last_error_code, sent_at, next_attempt_at, deadline_at
		FROM deliveries
		WHERE campaign_id = $1
		  AND ($2 = '' OR status = $2) AND ($3 = '' OR channel = $3) AND ($4 = '' OR final_reason = $4)
		  AND ($5 = '' OR id > $5::uuid)
		ORDER BY id LIMIT $6`, id, f.Status, f.Channel, f.FinalReason, f.Cursor, limit+1)
	if err != nil {
		return DeliveryPage{}, fmt.Errorf("list deliveries: %w", err)
	}
	defer rows.Close()
	page := DeliveryPage{Items: []DeliveryItem{}}
	for rows.Next() {
		var d DeliveryItem
		if err := rows.Scan(&d.ID, &d.UserID, &d.Channel, &d.Recipient, &d.Status, &d.FinalReason, &d.AttemptCount,
			&d.ErrorCount, &d.ThrottleCount, &d.LastErrorCode, &d.SentAt, &d.NextAttemptAt, &d.DeadlineAt); err != nil {
			return DeliveryPage{}, fmt.Errorf("list deliveries: %w", err)
		}
		page.Items = append(page.Items, d)
	}
	if err := rows.Err(); err != nil {
		return DeliveryPage{}, fmt.Errorf("list deliveries: %w", err)
	}
	if len(page.Items) > limit {
		page.Items = page.Items[:limit]
		page.NextCursor = page.Items[limit-1].ID
	}
	return page, nil
}

// AttemptItem is one send attempt of a delivery.
type AttemptItem struct {
	AttemptNo  int        `json:"attempt_no"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at"`
	Outcome    *string    `json:"outcome"`
	HTTPStatus *int       `json:"http_status"`
	Error      *string    `json:"error"`
	LatencyMS  *int       `json:"latency_ms"`
}

// Attempts returns the attempt history of one delivery of the campaign.
func (s *Service) Attempts(ctx context.Context, campaignID, deliveryID string) ([]AttemptItem, error) {
	if _, err := load(ctx, s.pool, campaignID, false); err != nil {
		return nil, err
	}
	if !validUUID(deliveryID) {
		return nil, errf(CodeNotFound, nil, "%q teslimatı bulunamadı", deliveryID)
	}
	var exists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM deliveries WHERE id = $1 AND campaign_id = $2)`,
		deliveryID, campaignID).Scan(&exists); err != nil {
		return nil, fmt.Errorf("find delivery: %w", err)
	}
	if !exists {
		return nil, errf(CodeNotFound, nil, "%q teslimatı bu kampanyada bulunamadı", deliveryID)
	}
	rows, err := s.pool.Query(ctx, `
		SELECT attempt_no, started_at, finished_at, outcome, http_status, error, latency_ms
		FROM delivery_attempts WHERE delivery_id = $1 ORDER BY attempt_no`, deliveryID)
	if err != nil {
		return nil, fmt.Errorf("list attempts: %w", err)
	}
	defer rows.Close()
	out := []AttemptItem{}
	for rows.Next() {
		var a AttemptItem
		if err := rows.Scan(&a.AttemptNo, &a.StartedAt, &a.FinishedAt, &a.Outcome, &a.HTTPStatus, &a.Error, &a.LatencyMS); err != nil {
			return nil, fmt.Errorf("list attempts: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
