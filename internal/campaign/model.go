package campaign

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"smartcampaigncomposer/internal/audience"
	"smartcampaigncomposer/internal/content"
)

// Campaign statuses (ARCHITECTURE §5).
const (
	StatusDraft        = "draft"
	StatusSegmentReady = "segment_ready"
	StatusContentReady = "content_ready"
	StatusSending      = "sending"
	StatusCompleted    = "completed"
	StatusCancelled    = "cancelled"
)

// Limits on user input.
const (
	MaxNameLen  = 200
	MaxBriefLen = 4000
)

// Campaign is a row of the campaigns table.
type Campaign struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Brief    string   `json:"brief"`
	Status   string   `json:"status"`
	Channels []string `json:"channels"`

	Segment            json.RawMessage `json:"segment"`
	SegmentExplanation *string         `json:"segment_explanation"`
	SegmentVersion     int             `json:"segment_version"`

	SMSBody        *string `json:"sms_body"`
	EmailSubject   *string `json:"email_subject"`
	EmailBody      *string `json:"email_body"`
	ContentVersion int     `json:"content_version"`

	ApprovedAt             *time.Time      `json:"approved_at"`
	ApprovedSegmentVersion *int            `json:"approved_segment_version"`
	ApprovedContentVersion *int            `json:"approved_content_version"`
	ApprovedContentHash    *string         `json:"approved_content_hash"`
	AudienceBreakdown      json.RawMessage `json:"audience_breakdown"`
	CancelledAt            *time.Time      `json:"cancelled_at"`
	CompletedAt            *time.Time      `json:"completed_at"`
	CreatedAt              time.Time       `json:"created_at"`
	UpdatedAt              time.Time       `json:"updated_at"`
}

// editable reports whether the definition (segment, content) may change.
func (c Campaign) editable() bool {
	switch c.Status {
	case StatusDraft, StatusSegmentReady, StatusContentReady:
		return true
	}
	return false
}

// contentChannels returns the campaign's channels as content.Channel.
func (c Campaign) contentChannels() []content.Channel {
	out := make([]content.Channel, len(c.Channels))
	for i, ch := range c.Channels {
		out[i] = content.Channel(ch)
	}
	return out
}

func (c Campaign) hasChannel(ch content.Channel) bool {
	for _, x := range c.Channels {
		if x == string(ch) {
			return true
		}
	}
	return false
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// Querier is what the service needs from a pool or a transaction.
type Querier interface {
	audience.Querier
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

const campaignColumns = `id::text, name, brief, status, channels,
	segment, segment_explanation, segment_version,
	sms_body, email_subject, email_body, content_version,
	approved_at, approved_segment_version, approved_content_version, approved_content_hash,
	audience_breakdown, cancelled_at, completed_at, created_at, updated_at`

func scanCampaign(row pgx.Row) (Campaign, error) {
	var c Campaign
	var seg, aud []byte
	err := row.Scan(&c.ID, &c.Name, &c.Brief, &c.Status, &c.Channels,
		&seg, &c.SegmentExplanation, &c.SegmentVersion,
		&c.SMSBody, &c.EmailSubject, &c.EmailBody, &c.ContentVersion,
		&c.ApprovedAt, &c.ApprovedSegmentVersion, &c.ApprovedContentVersion, &c.ApprovedContentHash,
		&aud, &c.CancelledAt, &c.CompletedAt, &c.CreatedAt, &c.UpdatedAt)
	if err != nil {
		return Campaign{}, err
	}
	c.Segment, c.AudienceBreakdown = seg, aud
	return c, nil
}

// load reads a campaign; lock takes a row lock (FOR UPDATE) inside a
// transaction. Unknown or malformed ids are NOT_FOUND.
func load(ctx context.Context, q Querier, id string, lock bool) (Campaign, error) {
	if !validUUID(id) {
		return Campaign{}, errf(CodeNotFound, nil, "%q kampanyası bulunamadı", id)
	}
	sql := `SELECT ` + campaignColumns + ` FROM campaigns WHERE id = $1`
	if lock {
		sql += ` FOR UPDATE`
	}
	c, err := scanCampaign(q.QueryRow(ctx, sql, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Campaign{}, errf(CodeNotFound, nil, "%q kampanyası bulunamadı", id)
	}
	if err != nil {
		return Campaign{}, fmt.Errorf("load campaign: %w", err)
	}
	return c, nil
}

func validUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, r := range s {
		switch {
		case i == 8 || i == 13 || i == 18 || i == 23:
			if r != '-' {
				return false
			}
		case (r < '0' || r > '9') && (r < 'a' || r > 'f') && (r < 'A' || r > 'F'):
			return false
		}
	}
	return true
}
