package delivery

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Delivery is a claimed row: the snapshot payload, its counters and the lease
// that fences every later write.
type Delivery struct {
	ID          string
	CampaignID  string
	UserID      int64
	Channel     string
	Recipient   string
	Subject     *string
	Body        string
	SMSEncoding *string

	AttemptCount  int
	ErrorCount    int
	ThrottleCount int
	DeadlineAt    time.Time

	LeaseToken string
	// WasInFlight marks a row reclaimed after its in_flight lease expired:
	// that attempt was counted as ambiguous (error_count+1) by the claim.
	WasInFlight bool
}

func micros(d time.Duration) int64 { return d.Microseconds() }

// DB runs the claim and pre-send transactions. It is the connection pool in
// tests and maintenance, and the dispatcher's lock session in production
// (ARCHITECTURE §7.1): a transaction committed on the session that holds the
// channel's advisory lock was committed while the lock was held.
type DB interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Claim leases up to batch due rows of channel for workerID (ARCHITECTURE
// §7.3). Due rows are pending or retry_scheduled rows whose time has come,
// and leased or in_flight rows whose lease expired, of sending campaigns
// only. An expired in_flight row is an attempt with unknown outcome: its
// error_count grows by one and its open attempt record is closed as
// lease_expired, in the same transaction. An expired leased row never started
// an attempt and costs nothing.
func Claim(ctx context.Context, db DB, channel, workerID string, batch int, lease time.Duration) ([]Delivery, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin claim: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	rows, err := tx.Query(ctx, `
		WITH picked AS (
		  SELECT d.id, (d.status = 'in_flight') AS was_in_flight
		  FROM deliveries d
		  JOIN campaigns c ON c.id = d.campaign_id AND c.status = 'sending'
		  WHERE d.channel = $1
		    AND (   (d.status IN ('pending', 'retry_scheduled') AND d.next_attempt_at <= now())
		         OR (d.status IN ('leased', 'in_flight')        AND d.locked_until   <  now()))
		  ORDER BY d.next_attempt_at
		  LIMIT $2
		  FOR UPDATE OF d SKIP LOCKED
		)
		UPDATE deliveries d SET
		  status          = 'leased',
		  error_count     = d.error_count + CASE WHEN picked.was_in_flight THEN 1 ELSE 0 END,
		  last_error_code = CASE WHEN picked.was_in_flight THEN 'lease_expired' ELSE d.last_error_code END,
		  last_error      = CASE WHEN picked.was_in_flight THEN 'lease expired while in flight; outcome unknown' ELSE d.last_error END,
		  locked_by       = $3,
		  locked_until    = now() + $4 * interval '1 microsecond',
		  lease_token     = gen_random_uuid(),
		  updated_at      = now()
		FROM picked WHERE d.id = picked.id
		RETURNING d.id, d.campaign_id, d.user_id, d.channel, d.recipient, d.subject, d.body, d.sms_encoding,
		          d.attempt_count, d.error_count, d.throttle_count, d.deadline_at, d.lease_token::text,
		          picked.was_in_flight`,
		channel, batch, workerID, micros(lease))
	if err != nil {
		return nil, fmt.Errorf("claim: %w", err)
	}
	var out []Delivery
	var reclaimed []string
	for rows.Next() {
		var d Delivery
		if err := rows.Scan(&d.ID, &d.CampaignID, &d.UserID, &d.Channel, &d.Recipient, &d.Subject, &d.Body,
			&d.SMSEncoding, &d.AttemptCount, &d.ErrorCount, &d.ThrottleCount, &d.DeadlineAt, &d.LeaseToken,
			&d.WasInFlight); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan claimed row: %w", err)
		}
		if d.WasInFlight {
			reclaimed = append(reclaimed, d.ID)
		}
		out = append(out, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("claim rows: %w", err)
	}
	if len(reclaimed) > 0 {
		if _, err := tx.Exec(ctx, `
			UPDATE delivery_attempts SET finished_at = now(), outcome = 'lease_expired'
			WHERE delivery_id = ANY($1::uuid[]) AND finished_at IS NULL`, reclaimed); err != nil {
			return nil, fmt.Errorf("close expired attempts: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit claim: %w", err)
	}
	// Claim order is next_attempt_at; keep it for the pacer.
	return out, nil
}

// PreSendOutcome is the result of the pre-send transaction.
type PreSendOutcome struct {
	// Proceed: the row is in_flight, attempt AttemptNo is recorded and the
	// HTTP request may start. Reservation is the single-use handle that
	// either starts the request or takes the attempt back.
	Proceed     bool
	AttemptNo   int
	Reservation *Reservation
	// Lost: the lease is gone (another worker, a cancellation) or the caller
	// no longer owns the dispatch lock. Nothing was written.
	Lost bool
	// Status and FinalReason are set when the row was closed without sending.
	Status      string
	FinalReason string
}

// PreSend runs the pre-send transaction (ARCHITECTURE §7.4). owned is asked
// inside the transaction, after the row lock and before the commit: when it
// reports false the transaction rolls back and nothing is started, so a
// dispatcher that has lost its lock cannot mark a new attempt.
func PreSend(ctx context.Context, db DB, d Delivery, p Policy, owned func() bool) (PreSendOutcome, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return PreSendOutcome{}, fmt.Errorf("begin pre-send: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var status, campaignStatus string
	var consent *string
	var attempts, errorsN int
	var pastDeadline bool
	err = tx.QueryRow(ctx, `
		SELECT d.status, d.attempt_count, d.error_count, d.deadline_at < now(), c.status, uc.status
		FROM deliveries d
		JOIN campaigns c ON c.id = d.campaign_id
		LEFT JOIN user_consents uc ON uc.user_id = d.user_id AND uc.channel = d.channel
		WHERE d.id = $1 AND d.lease_token = $2
		FOR UPDATE OF d`, d.ID, d.LeaseToken).Scan(&status, &attempts, &errorsN, &pastDeadline, &campaignStatus, &consent)
	if errors.Is(err, pgx.ErrNoRows) {
		return PreSendOutcome{Lost: true}, nil
	}
	if err != nil {
		return PreSendOutcome{}, fmt.Errorf("pre-send select: %w", err)
	}
	if status != StatusLeased {
		return PreSendOutcome{Lost: true}, nil
	}

	closeAs := func(st, reason string) (PreSendOutcome, error) {
		if _, err := tx.Exec(ctx, `
			UPDATE deliveries SET status = $3, final_reason = $4,
			  locked_by = NULL, locked_until = NULL, lease_token = NULL, updated_at = now()
			WHERE id = $1 AND lease_token = $2`, d.ID, d.LeaseToken, st, reason); err != nil {
			return PreSendOutcome{}, fmt.Errorf("pre-send close: %w", err)
		}
		if err := tx.Commit(ctx); err != nil {
			return PreSendOutcome{}, fmt.Errorf("commit pre-send: %w", err)
		}
		return PreSendOutcome{Status: st, FinalReason: reason}, nil
	}

	switch {
	case campaignStatus == "cancelled":
		return closeAs(StatusCancelled, ReasonCampaignCancelled)
	case consent == nil || *consent != "granted":
		return closeAs(StatusSkipped, ReasonConsentRevoked)
	case attempts >= p.MaxAttemptsTotal:
		return closeAs(StatusFailed, ReasonAttemptsExhausted)
	case errorsN >= p.MaxErrorAttempts:
		return closeAs(StatusFailed, ReasonRetriesExhausted)
	case pastDeadline:
		return closeAs(StatusFailed, ReasonRetryDeadlineExceeded)
	}

	if !owned() {
		return PreSendOutcome{Lost: true}, nil
	}

	attemptNo := attempts + 1
	if _, err := tx.Exec(ctx, `
		UPDATE deliveries SET status = 'in_flight', attempt_count = attempt_count + 1,
		  locked_until = now() + $3 * interval '1 microsecond', updated_at = now()
		WHERE id = $1 AND lease_token = $2`, d.ID, d.LeaseToken, micros(p.Lease)); err != nil {
		return PreSendOutcome{}, fmt.Errorf("pre-send update: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO delivery_attempts (delivery_id, attempt_no, lease_token, started_at)
		VALUES ($1, $2, $3, now())`, d.ID, attemptNo, d.LeaseToken); err != nil {
		return PreSendOutcome{}, fmt.Errorf("insert attempt: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return PreSendOutcome{}, fmt.Errorf("commit pre-send: %w", err)
	}
	return PreSendOutcome{Proceed: true, AttemptNo: attemptNo, Reservation: newReservation(d, attemptNo)}, nil
}

// FinishOutcome is the result of the result transaction.
type FinishOutcome struct {
	// Lost: the lease was no longer ours. Only the attempt record was written
	// (if the claim had not already closed it as lease_expired); the delivery
	// row belongs to whoever holds the lease now.
	Lost     bool
	Decision Decision
}

// Finish runs the result transaction (ARCHITECTURE §7.5, §7.7) for attempt
// attemptNo. Every write is fenced by the lease token, so a dispatcher that
// lost the row cannot overwrite the state written by the new owner.
func Finish(ctx context.Context, pool *pgxpool.Pool, d Delivery, attemptNo int, r Result, p Policy, jitter func(time.Duration) time.Duration) (FinishOutcome, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return FinishOutcome{}, fmt.Errorf("begin finish: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var httpStatus *int
	if r.HTTPStatus != 0 {
		httpStatus = &r.HTTPStatus
	}
	if _, err := tx.Exec(ctx, `
		UPDATE delivery_attempts SET finished_at = now(), outcome = $4, http_status = $5, error = $6, latency_ms = $7
		WHERE delivery_id = $1 AND attempt_no = $2 AND lease_token = $3 AND finished_at IS NULL`,
		d.ID, attemptNo, d.LeaseToken, string(r.Class), httpStatus, nullIfEmpty(r.Error), int(r.Latency.Milliseconds())); err != nil {
		return FinishOutcome{}, fmt.Errorf("record attempt: %w", err)
	}

	var c Counters
	var deadline, now time.Time
	var campaignStatus string
	err = tx.QueryRow(ctx, `
		SELECT d.attempt_count, d.error_count, d.throttle_count, d.deadline_at, now(), c.status
		FROM deliveries d JOIN campaigns c ON c.id = d.campaign_id
		WHERE d.id = $1 AND d.lease_token = $2 AND d.status = 'in_flight'
		FOR UPDATE OF d`, d.ID, d.LeaseToken).Scan(&c.Attempts, &c.Errors, &c.Throttles, &deadline, &now, &campaignStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		if err := tx.Commit(ctx); err != nil {
			return FinishOutcome{}, fmt.Errorf("commit lost finish: %w", err)
		}
		return FinishOutcome{Lost: true}, nil
	}
	if err != nil {
		return FinishOutcome{}, fmt.Errorf("finish select: %w", err)
	}

	c = c.Apply(r.Class)
	dec := Decide(p, r, c, campaignStatus == "cancelled", now, deadline, jitter)

	var finalReason, providerID, errCode, errText *string
	if dec.FinalReason != "" {
		finalReason = &dec.FinalReason
	}
	if r.ProviderMessageID != "" {
		providerID = &r.ProviderMessageID
	}
	errCode, errText = nullIfEmpty(r.ErrorCode), nullIfEmpty(r.Error)
	var next *time.Time
	if dec.Status == StatusRetryScheduled {
		next = &dec.NextAttempt
	}
	if _, err := tx.Exec(ctx, `
		UPDATE deliveries SET
		  status              = $3,
		  final_reason        = $4,
		  error_count         = $5,
		  throttle_count      = $6,
		  next_attempt_at     = coalesce($7, next_attempt_at),
		  provider_message_id = coalesce($8, provider_message_id),
		  sent_at             = CASE WHEN $3 = 'sent' THEN now() ELSE sent_at END,
		  last_error_code     = CASE WHEN $3 = 'sent' THEN last_error_code ELSE $9 END,
		  last_error          = CASE WHEN $3 = 'sent' THEN last_error ELSE $10 END,
		  locked_by = NULL, locked_until = NULL, lease_token = NULL,
		  updated_at          = now()
		WHERE id = $1 AND lease_token = $2 AND status = 'in_flight'`,
		d.ID, d.LeaseToken, dec.Status, finalReason, c.Errors, c.Throttles, next, providerID, errCode, errText); err != nil {
		return FinishOutcome{}, fmt.Errorf("finish update: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return FinishOutcome{}, fmt.Errorf("commit finish: %w", err)
	}
	return FinishOutcome{Decision: dec}, nil
}

func nullIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// UndoOutcome reports what taking back an unstarted attempt did.
type UndoOutcome struct {
	// Done: the row was changed. False means the lease was no longer ours or
	// the row had moved on; nothing was written then.
	Done        bool
	Status      string
	FinalReason string
}

// errAttemptMismatch: the open attempt record did not match the row; the
// transaction is rolled back rather than leave the two inconsistent.
var errAttemptMismatch = errors.New("open attempt record does not match the delivery row")

// ReleaseAfterFailedPreSend returns a row whose pre-send transaction failed,
// without waiting for its lease to expire. The caller must not have started
// an HTTP request for it (the pre-send returned an error, so no Reservation
// exists). Depending on whether the failed transaction committed after all:
// a row still leased with our token goes back to pending, and a row that
// became in_flight has its attempt taken back as in Reservation.Undo.
func ReleaseAfterFailedPreSend(ctx context.Context, pool *pgxpool.Pool, d Delivery) (UndoOutcome, error) {
	return takeBack(ctx, pool, d, 0)
}

// takeBack reverts an attempt that never started (attemptNo > 0: that
// attempt; 0: whatever pre-send left behind for this lease). Every read and
// write is fenced by the lease token, in one transaction:
//   - in_flight with the attempt: the open attempt record is deleted (exactly
//     one row, otherwise rollback), attempt_count goes down by one and the row
//     is released, as pending or retry_scheduled, or closed as
//     cancelled / campaign_cancelled when its campaign was cancelled
//     meanwhile (a cancelled campaign is never claimed again, so pending
//     would leave the row stranded);
//   - leased (only with attemptNo 0): released, or closed if cancelled.
func takeBack(ctx context.Context, pool *pgxpool.Pool, d Delivery, attemptNo int) (UndoOutcome, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return UndoOutcome{}, fmt.Errorf("take back attempt: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var status, campaignStatus string
	var attempts int
	err = tx.QueryRow(ctx, `
		SELECT d.status, d.attempt_count, c.status
		FROM deliveries d JOIN campaigns c ON c.id = d.campaign_id
		WHERE d.id = $1 AND d.lease_token = $2
		FOR UPDATE OF d`, d.ID, d.LeaseToken).Scan(&status, &attempts, &campaignStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		return UndoOutcome{}, nil
	}
	if err != nil {
		return UndoOutcome{}, fmt.Errorf("take back select: %w", err)
	}

	cancelled := campaignStatus == "cancelled"
	var undoAttempt bool
	switch {
	case status == StatusInFlight && (attemptNo == 0 || attemptNo == attempts):
		undoAttempt, attemptNo = true, attempts
	case status == StatusLeased && attemptNo == 0:
	default:
		return UndoOutcome{}, nil
	}

	if undoAttempt {
		tag, err := tx.Exec(ctx, `
			DELETE FROM delivery_attempts
			WHERE delivery_id = $1 AND attempt_no = $2 AND lease_token = $3 AND finished_at IS NULL`,
			d.ID, attemptNo, d.LeaseToken)
		if err != nil {
			return UndoOutcome{}, fmt.Errorf("take back attempt record: %w", err)
		}
		if tag.RowsAffected() != 1 {
			return UndoOutcome{}, fmt.Errorf("take back delivery %s attempt %d: %w (%d records)",
				d.ID, attemptNo, errAttemptMismatch, tag.RowsAffected())
		}
	}

	out := UndoOutcome{Done: true, Status: StatusPending}
	remaining := attempts
	if undoAttempt {
		remaining--
	}
	switch {
	case cancelled:
		out.Status, out.FinalReason = StatusCancelled, ReasonCampaignCancelled
	case remaining > 0:
		out.Status = StatusRetryScheduled
	}
	var reason *string
	if out.FinalReason != "" {
		reason = &out.FinalReason
	}
	tag, err := tx.Exec(ctx, `
		UPDATE deliveries SET status = $3, final_reason = $4, attempt_count = $5,
		  locked_by = NULL, locked_until = NULL, lease_token = NULL, updated_at = now()
		WHERE id = $1 AND lease_token = $2`, d.ID, d.LeaseToken, out.Status, reason, remaining)
	if err != nil {
		return UndoOutcome{}, fmt.Errorf("take back update: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return UndoOutcome{}, fmt.Errorf("take back delivery %s: row changed under its lock", d.ID)
	}
	if err := tx.Commit(ctx); err != nil {
		return UndoOutcome{}, fmt.Errorf("take back commit: %w", err)
	}
	return out, nil
}

// ReleaseLeases returns claimed rows that never started an attempt to
// pending (graceful shutdown or lost lock). Only rows still leased with the
// given token are touched: rows another worker re-leased, rows that moved on
// and rows a cancellation closed are left alone.
func ReleaseLeases(ctx context.Context, pool *pgxpool.Pool, ds []Delivery) (int64, error) {
	if len(ds) == 0 {
		return 0, nil
	}
	ids := make([]string, len(ds))
	tokens := make([]string, len(ds))
	for i, d := range ds {
		ids[i], tokens[i] = d.ID, d.LeaseToken
	}
	tag, err := pool.Exec(ctx, `
		UPDATE deliveries d SET status = 'pending', locked_by = NULL, locked_until = NULL, lease_token = NULL,
		  updated_at = now()
		FROM unnest($1::uuid[], $2::uuid[]) AS r(id, token)
		WHERE d.id = r.id AND d.lease_token = r.token AND d.status = 'leased'`, ids, tokens)
	if err != nil {
		return 0, fmt.Errorf("release leases: %w", err)
	}
	return tag.RowsAffected(), nil
}

// SweepDeadlines fails every row that can no longer be sent before its
// deadline and that no attempt is running for (ARCHITECTURE §7.7.1):
// pending, retry_scheduled, and leased rows whose lease expired. in_flight
// rows are left to their result transaction or to the claim.
func SweepDeadlines(ctx context.Context, pool *pgxpool.Pool) (int64, error) {
	tag, err := pool.Exec(ctx, `
		UPDATE deliveries SET status = 'failed', final_reason = 'retry_deadline_exceeded',
		  locked_by = NULL, locked_until = NULL, lease_token = NULL, updated_at = now()
		WHERE status IN ('pending', 'retry_scheduled', 'leased')
		  AND deadline_at < now()
		  AND (status <> 'leased' OR locked_until < now())`)
	if err != nil {
		return 0, fmt.Errorf("sweep deadlines: %w", err)
	}
	return tag.RowsAffected(), nil
}

// FinishCampaigns does the completion work (ARCHITECTURE §5, §7.6):
//   - in cancelled campaigns, in_flight rows whose lease expired (the worker
//     died mid-request) become cancelled / cancelled_outcome_unknown and are
//     never retried; their open attempt is closed as lease_expired;
//   - sending campaigns without non-terminal deliveries become completed.
func FinishCampaigns(ctx context.Context, pool *pgxpool.Pool) (unknown int64, completed []string, err error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return 0, nil, fmt.Errorf("begin finisher: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	rows, err := tx.Query(ctx, `
		UPDATE deliveries d SET status = 'cancelled', final_reason = 'cancelled_outcome_unknown',
		  last_error_code = 'lease_expired', last_error = 'campaign cancelled; outcome of the last attempt unknown',
		  locked_by = NULL, locked_until = NULL, lease_token = NULL, updated_at = now()
		FROM campaigns c
		WHERE c.id = d.campaign_id AND c.status = 'cancelled'
		  AND d.status = 'in_flight' AND d.locked_until < now()
		RETURNING d.id`)
	if err != nil {
		return 0, nil, fmt.Errorf("close unknown outcomes: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return 0, nil, fmt.Errorf("collect unknown outcomes: %w", err)
	}
	if len(ids) > 0 {
		if _, err := tx.Exec(ctx, `
			UPDATE delivery_attempts SET finished_at = now(), outcome = 'lease_expired'
			WHERE delivery_id = ANY($1::uuid[]) AND finished_at IS NULL`, ids); err != nil {
			return 0, nil, fmt.Errorf("close unknown attempts: %w", err)
		}
	}

	rows, err = tx.Query(ctx, `
		UPDATE campaigns c SET status = 'completed', completed_at = now(), updated_at = now()
		WHERE c.status = 'sending'
		  AND NOT EXISTS (
		    SELECT 1 FROM deliveries d
		    WHERE d.campaign_id = c.id AND d.status IN ('pending', 'leased', 'in_flight', 'retry_scheduled'))
		RETURNING c.id::text`)
	if err != nil {
		return 0, nil, fmt.Errorf("complete campaigns: %w", err)
	}
	completed, err = pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return 0, nil, fmt.Errorf("collect completed campaigns: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, nil, fmt.Errorf("commit finisher: %w", err)
	}
	return int64(len(ids)), completed, nil
}

// CancelCampaign cancels a sending campaign (ARCHITECTURE §7.6) and reports
// whether it did; false means the campaign was not sending (already
// completed or cancelled, or never approved). Deliveries that have not
// started an attempt (pending, retry_scheduled, leased) are cancelled at once
// and lose their lease, so a sender holding one finds nothing in its
// pre-send transaction. in_flight rows are left to their result.
func CancelCampaign(ctx context.Context, pool *pgxpool.Pool, campaignID string) (bool, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin cancel: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tag, err := tx.Exec(ctx, `
		UPDATE campaigns SET status = 'cancelled', cancelled_at = now(), updated_at = now()
		WHERE id = $1 AND status = 'sending'`, campaignID)
	if err != nil {
		return false, fmt.Errorf("cancel campaign: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return false, nil
	}
	if _, err := tx.Exec(ctx, `
		UPDATE deliveries SET status = 'cancelled', final_reason = 'campaign_cancelled',
		  locked_by = NULL, locked_until = NULL, lease_token = NULL, updated_at = now()
		WHERE campaign_id = $1 AND status IN ('pending', 'retry_scheduled', 'leased')`, campaignID); err != nil {
		return false, fmt.Errorf("cancel deliveries: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("commit cancel: %w", err)
	}
	return true, nil
}

// QueueDepth counts non-terminal deliveries by channel and status, for logs.
func QueueDepth(ctx context.Context, pool *pgxpool.Pool) (map[string]map[string]int, error) {
	rows, err := pool.Query(ctx, `
		SELECT channel, status, count(*) FROM deliveries
		WHERE status IN ('pending', 'leased', 'in_flight', 'retry_scheduled')
		GROUP BY channel, status`)
	if err != nil {
		return nil, fmt.Errorf("queue depth: %w", err)
	}
	defer rows.Close()
	out := map[string]map[string]int{}
	for rows.Next() {
		var ch, st string
		var n int
		if err := rows.Scan(&ch, &st, &n); err != nil {
			return nil, fmt.Errorf("scan queue depth: %w", err)
		}
		if out[ch] == nil {
			out[ch] = map[string]int{}
		}
		out[ch][st] = n
	}
	return out, rows.Err()
}
