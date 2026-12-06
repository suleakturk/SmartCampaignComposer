package campaign

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"smartcampaigncomposer/internal/audience"
	"smartcampaigncomposer/internal/content"
	"smartcampaigncomposer/internal/llm"
	"smartcampaigncomposer/internal/segment"
)

// ContentResult is the response of content generation and editing.
type ContentResult struct {
	SMSBody        string          `json:"sms_body"`
	EmailSubject   string          `json:"email_subject"`
	EmailBody      string          `json:"email_body"`
	Validation     []content.Issue `json:"validation"`
	ContentVersion int             `json:"content_version"`
	Status         string          `json:"status"`
	// Saved is false when the content had errors and nothing was stored.
	Saved bool `json:"saved"`
}

func orEmptyContentIssues(in []content.Issue) []content.Issue {
	if in == nil {
		return []content.Issue{}
	}
	return in
}

// maxValueLens returns the longest first name, last name and city name among
// the users the segment matches, for the worst-case length estimate of the
// template validation (Phase 2 debt: pass real maxima, not the default).
// Length is in characters; a value with characters outside the BMP is
// undercounted by one unit per such character, which the exact check at
// preview and approval catches.
func maxValueLens(ctx context.Context, q Querier, c Campaign) (map[string]int, error) {
	if len(c.Segment) == 0 {
		return nil, nil
	}
	node, err := parseSegment(c.Segment)
	if err != nil {
		return nil, err
	}
	now, err := dbNow(ctx, q)
	if err != nil {
		return nil, err
	}
	frag, err := segment.Compile(node, segment.CompileOptions{Now: now})
	if err != nil {
		return nil, err
	}
	var first, last, city int
	err = q.QueryRow(ctx, `
		SELECT coalesce(max(char_length(u.first_name)), 0), coalesce(max(char_length(u.last_name)), 0),
		       coalesce(max(char_length(ci.name)), 0)
		FROM users u JOIN cities ci ON ci.code = u.city_code WHERE `+frag.SQL, frag.Args...).Scan(&first, &last, &city)
	if err != nil {
		return nil, fmt.Errorf("measure audience values: %w", err)
	}
	m := map[string]int{}
	for k, v := range map[string]int{content.VarFirstName: first, content.VarLastName: last, content.VarCity: city} {
		if v > 0 {
			m[k] = v
		}
	}
	return m, nil
}

// contentFields are the three message fields of a campaign.
type contentFields struct {
	SMSBody, EmailSubject, EmailBody string
}

// validateContent checks the fields against the campaign's channels: every
// requested channel is validated as a template, fields of channels that were
// not requested must be empty.
func validateContent(c Campaign, f contentFields, maxLen map[string]int) []content.Issue {
	opts := content.Options{Brief: c.Brief, MaxValueLen: maxLen}
	var issues []content.Issue
	if c.hasChannel(content.SMS) {
		issues = append(issues, content.ValidateSMS(f.SMSBody, opts)...)
	} else if f.SMSBody != "" {
		issues = append(issues, notRequested(content.FieldSMSBody))
	}
	if c.hasChannel(content.Email) {
		issues = append(issues, content.ValidateEmail(f.EmailSubject, f.EmailBody, opts)...)
	} else {
		if f.EmailSubject != "" {
			issues = append(issues, notRequested(content.FieldEmailSubject))
		}
		if f.EmailBody != "" {
			issues = append(issues, notRequested(content.FieldEmailBody))
		}
	}
	return issues
}

func notRequested(field string) content.Issue {
	return content.Issue{Field: field, Code: "channel_not_requested", Severity: content.SeverityError,
		Message: "this campaign does not use that channel; leave the field empty"}
}

func requireSegment(c Campaign) error {
	if len(c.Segment) == 0 || c.Status == StatusDraft {
		return errf(CodeInvalidState, nil, "the campaign needs a segment before its content")
	}
	return nil
}

// saveContent stores validated content if the campaign is still at baseVersion.
func (s *Service) saveContent(ctx context.Context, id string, baseVersion int, f contentFields) (Campaign, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Campaign{}, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	c, err := load(ctx, tx, id, true)
	if err != nil {
		return Campaign{}, err
	}
	if err := requireEditable(c); err != nil {
		return Campaign{}, err
	}
	if err := requireSegment(c); err != nil {
		return Campaign{}, err
	}
	if c.ContentVersion != baseVersion {
		return Campaign{}, errf(CodeVersionMismatch, map[string]int{"current_content_version": c.ContentVersion},
			"content_version is %d, not %d", c.ContentVersion, baseVersion)
	}
	var sms, subject, body *string
	if c.hasChannel(content.SMS) {
		sms = &f.SMSBody
	}
	if c.hasChannel(content.Email) {
		subject, body = &f.EmailSubject, &f.EmailBody
	}
	c, err = scanCampaign(tx.QueryRow(ctx, `
		UPDATE campaigns SET sms_body = $2, email_subject = $3, email_body = $4,
		       content_version = content_version + 1, status = 'content_ready', updated_at = now()
		WHERE id = $1 RETURNING `+campaignColumns, id, sms, subject, body))
	if err != nil {
		return Campaign{}, fmt.Errorf("save content: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return Campaign{}, fmt.Errorf("commit: %w", err)
	}
	return c, nil
}

func resultFor(c Campaign, issues []content.Issue, saved bool) ContentResult {
	return ContentResult{
		SMSBody: deref(c.SMSBody), EmailSubject: deref(c.EmailSubject), EmailBody: deref(c.EmailBody),
		Validation: orEmptyContentIssues(issues), ContentVersion: c.ContentVersion, Status: c.Status, Saved: saved,
	}
}

// GenerateContent asks the model for message content and streams it through
// onDelta (may be nil). Valid content (warnings allowed) replaces the
// campaign's content (version+1, status content_ready); content with errors
// is returned and stored nowhere.
func (s *Service) GenerateContent(ctx context.Context, id string, onDelta func(llm.ContentDelta)) (ContentResult, error) {
	c, err := load(ctx, s.pool, id, false)
	if err != nil {
		return ContentResult{}, err
	}
	if err := requireEditable(c); err != nil {
		return ContentResult{}, err
	}
	if err := requireSegment(c); err != nil {
		return ContentResult{}, err
	}
	maxLen, err := maxValueLens(ctx, s.pool, c)
	if err != nil {
		return ContentResult{}, err
	}
	prop, usage, err := s.llm.StreamContent(ctx, llm.ContentRequest{
		Brief: c.Brief, Channels: c.contentChannels(), MaxValueLen: maxLen,
	}, onDelta)
	s.recordCalls(ctx, c.ID, llm.KindContent, usage)
	if err != nil {
		return ContentResult{}, llmError(err)
	}
	if !prop.Valid() {
		return ContentResult{
			SMSBody: prop.SMSBody, EmailSubject: prop.EmailSubject, EmailBody: prop.EmailBody,
			Validation: orEmptyContentIssues(prop.Issues), ContentVersion: c.ContentVersion, Status: c.Status,
		}, nil
	}
	saved, err := s.saveContent(ctx, c.ID, c.ContentVersion, contentFields{prop.SMSBody, prop.EmailSubject, prop.EmailBody})
	if err != nil {
		return ContentResult{}, err
	}
	return resultFor(saved, prop.Issues, true), nil
}

// PutContentInput is the body of PUT /campaigns/{id}/content.
type PutContentInput struct {
	SMSBody            string `json:"sms_body"`
	EmailSubject       string `json:"email_subject"`
	EmailBody          string `json:"email_body"`
	BaseContentVersion int    `json:"base_content_version"`
}

// PutContent stores hand-edited content. Errors reject the edit with
// VALIDATION_FAILED and store nothing; warnings are stored and returned.
func (s *Service) PutContent(ctx context.Context, id string, in PutContentInput) (ContentResult, error) {
	c, err := load(ctx, s.pool, id, false)
	if err != nil {
		return ContentResult{}, err
	}
	if err := requireEditable(c); err != nil {
		return ContentResult{}, err
	}
	if err := requireSegment(c); err != nil {
		return ContentResult{}, err
	}
	maxLen, err := maxValueLens(ctx, s.pool, c)
	if err != nil {
		return ContentResult{}, err
	}
	f := contentFields{in.SMSBody, in.EmailSubject, in.EmailBody}
	issues := validateContent(c, f, maxLen)
	if content.HasErrors(issues) {
		return ContentResult{}, errf(CodeValidationFailed, issues, "content has %d problem(s)", len(issues))
	}
	saved, err := s.saveContent(ctx, id, in.BaseContentVersion, f)
	if err != nil {
		return ContentResult{}, err
	}
	return resultFor(saved, issues, true), nil
}

// ── rendering for preview and approval ───────────────────────────────────────

// prepared is one recipient's final message: exactly what a delivery row
// will hold.
type prepared struct {
	UserID       int64
	Channel      string
	Recipient    string
	Subject      *string
	Body         string
	Encoding     *string
	Units        *int
	Personalized map[string]string
}

// Violation is a recipient whose rendered message breaks a rule.
type Violation struct {
	UserID  int64  `json:"user_id"`
	Channel string `json:"channel"`
	Field   string `json:"field"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// CodeMissingValue marks a recipient whose data lacks a variable the
// template uses; the renderer never invents a replacement text.
const CodeMissingValue = "missing_variable_value"

type templates struct {
	sms, subject, body *content.Template
}

func parseTemplates(c Campaign) (templates, error) {
	var t templates
	var issues []content.Issue
	if c.hasChannel(content.SMS) {
		var is []content.Issue
		t.sms, is = content.Parse(content.FieldSMSBody, deref(c.SMSBody))
		issues = append(issues, is...)
	}
	if c.hasChannel(content.Email) {
		var is []content.Issue
		t.subject, is = content.Parse(content.FieldEmailSubject, deref(c.EmailSubject))
		issues = append(issues, is...)
		t.body, is = content.Parse(content.FieldEmailBody, deref(c.EmailBody))
		issues = append(issues, is...)
	}
	if content.HasErrors(issues) {
		return templates{}, errf(CodeValidationFailed, issues, "content has %d problem(s)", len(issues))
	}
	return t, nil
}

// prepareOne renders and exactly validates one recipient's message. A rule
// violation is returned as violations (nil prepared); the batch decides what
// to do with it.
func prepareOne(t templates, ch content.Channel, r audience.Recipient) (*prepared, []Violation) {
	viol := func(field, code, msg string) []Violation {
		return []Violation{{UserID: r.UserID, Channel: string(ch), Field: field, Code: code, Message: msg}}
	}
	vals := r.Values()
	p := &prepared{UserID: r.UserID, Channel: string(ch), Recipient: r.Address,
		Personalized: map[string]string{
			content.VarFirstName: r.FirstName, content.VarLastName: r.LastName, content.VarCity: r.CityName,
		}}
	var miss *content.MissingValueError
	switch ch {
	case content.SMS:
		text, err := content.Render(t.sms, vals)
		if errors.As(err, &miss) {
			return nil, viol(content.FieldSMSBody, CodeMissingValue, "no value for "+miss.Variable)
		}
		m, issues := content.ValidateRenderedSMS(text)
		if content.HasErrors(issues) {
			return nil, violationsFrom(r.UserID, ch, issues)
		}
		enc, units := string(m.Encoding), m.Units
		p.Body, p.Encoding, p.Units = text, &enc, &units
	case content.Email:
		subject, err := content.Render(t.subject, vals)
		if errors.As(err, &miss) {
			return nil, viol(content.FieldEmailSubject, CodeMissingValue, "no value for "+miss.Variable)
		}
		body, err := content.Render(t.body, vals)
		if errors.As(err, &miss) {
			return nil, viol(content.FieldEmailBody, CodeMissingValue, "no value for "+miss.Variable)
		}
		if issues := content.ValidateRenderedEmail(subject, body); content.HasErrors(issues) {
			return nil, violationsFrom(r.UserID, ch, issues)
		}
		p.Subject, p.Body = &subject, body
	}
	return p, nil
}

func violationsFrom(user int64, ch content.Channel, issues []content.Issue) []Violation {
	var out []Violation
	for _, i := range issues {
		if i.Severity == content.SeverityError {
			out = append(out, Violation{UserID: user, Channel: string(ch), Field: i.Field, Code: i.Code, Message: i.Message})
		}
	}
	return out
}

// renderAudience renders and exactly validates the message of every eligible
// recipient of every channel (ARCHITECTURE §6 step 4). It returns the
// prepared messages and the violations, per channel.
func renderAudience(ctx context.Context, q Querier, c Campaign, node segment.Node, now time.Time) (map[content.Channel][]*prepared, []Violation, error) {
	t, err := parseTemplates(c)
	if err != nil {
		return nil, nil, err
	}
	out := map[content.Channel][]*prepared{}
	var violations []Violation
	for _, ch := range c.contentChannels() {
		recs, err := audience.Recipients(ctx, q, node, ch, now)
		if err != nil {
			return nil, nil, err
		}
		for _, r := range recs {
			p, v := prepareOne(t, ch, r)
			if p != nil {
				out[ch] = append(out[ch], p)
			}
			violations = append(violations, v...)
		}
	}
	return out, violations, nil
}

// ── preview ──────────────────────────────────────────────────────────────────

// ChannelStats summarises the exact check over one channel's recipients.
type ChannelStats struct {
	Recipients       int         `json:"recipients"`
	GSM7             int         `json:"gsm7,omitempty"`
	UCS2             int         `json:"ucs2,omitempty"`
	MaxUnits         int         `json:"max_units,omitempty"`
	Violations       int         `json:"violations"`
	ViolationSamples []Violation `json:"violation_samples"`
}

// SampleMessage is one recipient's rendered message.
type SampleMessage struct {
	UserID    int64   `json:"user_id"`
	FirstName string  `json:"first_name"`
	City      string  `json:"city"`
	SMS       *SMSMsg `json:"sms,omitempty"`
	Email     *Email  `json:"email,omitempty"`
}

// SMSMsg is a rendered SMS with its measurement.
type SMSMsg struct {
	Text     string          `json:"text"`
	Encoding string          `json:"encoding"`
	Units    int             `json:"units"`
	Limit    int             `json:"limit"`
	Issues   []content.Issue `json:"issues"`
}

// Email is a rendered e-mail.
type Email struct {
	Subject string          `json:"subject"`
	Body    string          `json:"body"`
	Issues  []content.Issue `json:"issues"`
}

// PreviewResult is the response of GET /campaigns/{id}/content/preview.
type PreviewResult struct {
	Sample *SampleMessage          `json:"sample"`
	Stats  map[string]ChannelStats `json:"stats"`
}

// Preview renders the saved content for one user (userID 0: the first
// eligible recipient) and checks it against the whole audience.
func (s *Service) Preview(ctx context.Context, id string, userID int64) (PreviewResult, error) {
	c, err := load(ctx, s.pool, id, false)
	if err != nil {
		return PreviewResult{}, err
	}
	if c.ContentVersion == 0 {
		return PreviewResult{}, errf(CodeInvalidState, nil, "the campaign has no content yet")
	}
	node, err := parseSegment(c.Segment)
	if err != nil {
		return PreviewResult{}, err
	}
	now, err := dbNow(ctx, s.pool)
	if err != nil {
		return PreviewResult{}, err
	}
	batch, violations, err := renderAudience(ctx, s.pool, c, node, now)
	if err != nil {
		return PreviewResult{}, err
	}
	res := PreviewResult{Stats: map[string]ChannelStats{}}
	for _, ch := range c.contentChannels() {
		st := ChannelStats{ViolationSamples: []Violation{}}
		for _, p := range batch[ch] {
			st.Recipients++
			if p.Encoding != nil {
				if *p.Encoding == string(content.UCS2) {
					st.UCS2++
				} else {
					st.GSM7++
				}
				st.MaxUnits = max(st.MaxUnits, *p.Units)
			}
		}
		bad := map[int64]bool{}
		for _, v := range violations {
			if v.Channel == string(ch) {
				if !bad[v.UserID] && len(st.ViolationSamples) < 5 {
					st.ViolationSamples = append(st.ViolationSamples, v)
				}
				bad[v.UserID] = true
			}
		}
		st.Violations = len(bad)       // recipients that break a rule
		st.Recipients += st.Violations // eligible recipients, with and without a violation
		res.Stats[string(ch)] = st
	}
	res.Sample, err = s.sample(ctx, c, userID, batch)
	if err != nil {
		return PreviewResult{}, err
	}
	return res, nil
}

func (s *Service) sample(ctx context.Context, c Campaign, userID int64, batch map[content.Channel][]*prepared) (*SampleMessage, error) {
	if userID == 0 {
		for _, ch := range c.contentChannels() {
			if len(batch[ch]) > 0 {
				userID = batch[ch][0].UserID
				break
			}
		}
	}
	if userID == 0 {
		return nil, nil
	}
	var m SampleMessage
	var last string
	err := s.pool.QueryRow(ctx, `
		SELECT u.id, u.first_name, u.last_name, ci.name FROM users u JOIN cities ci ON ci.code = u.city_code WHERE u.id = $1`, userID).
		Scan(&m.UserID, &m.FirstName, &last, &m.City)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errf(CodeBadRequest, nil, "user %d does not exist", userID)
	}
	if err != nil {
		return nil, fmt.Errorf("load sample user: %w", err)
	}
	vals := content.Values{FirstName: m.FirstName, LastName: last, City: m.City}
	t, err := parseTemplates(c)
	if err != nil {
		return nil, err
	}
	if c.hasChannel(content.SMS) {
		sms := &SMSMsg{Issues: []content.Issue{}}
		if text, err := content.Render(t.sms, vals); err != nil {
			sms.Issues = append(sms.Issues, missing(content.FieldSMSBody, err))
		} else {
			meas, issues := content.ValidateRenderedSMS(text)
			sms.Text, sms.Encoding, sms.Units, sms.Limit = text, string(meas.Encoding), meas.Units, meas.Limit()
			sms.Issues = orEmptyContentIssues(issues)
		}
		m.SMS = sms
	}
	if c.hasChannel(content.Email) {
		subject, e1 := content.Render(t.subject, vals)
		body, e2 := content.Render(t.body, vals)
		em := &Email{Subject: subject, Body: body, Issues: []content.Issue{}}
		switch {
		case e1 != nil:
			em.Issues = append(em.Issues, missing(content.FieldEmailSubject, e1))
		case e2 != nil:
			em.Issues = append(em.Issues, missing(content.FieldEmailBody, e2))
		default:
			em.Issues = orEmptyContentIssues(content.ValidateRenderedEmail(subject, body))
		}
		m.Email = em
	}
	return &m, nil
}

func missing(field string, err error) content.Issue {
	return content.Issue{Field: field, Code: CodeMissingValue, Severity: content.SeverityError, Message: strings.TrimSpace(err.Error())}
}
