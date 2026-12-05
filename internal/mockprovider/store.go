package mockprovider

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Outcomes stored in idempotency_records.
const (
	outcomeAccepted = "accepted"
	outcomeRejected = "rejected"
)

// record is one row of provider.idempotency_records. Body is the jsonb value
// rendered by PostgreSQL; the first response and every replay both serve this
// exact text, so they are byte-identical.
type record struct {
	Key       string
	Channel   Channel
	Recipient string
	Hash      string
	Outcome   string
	Status    int
	Body      string
	MessageID *string
	CreatedAt time.Time
}

type recordStore struct{ pool *pgxpool.Pool }

const recordColumns = `idempotency_key, channel, recipient, payload_hash, outcome, http_status, response_body::text, provider_msg_id, created_at`

func scanRecord(row pgx.Row) (*record, error) {
	var r record
	var ch string
	if err := row.Scan(&r.Key, &ch, &r.Recipient, &r.Hash, &r.Outcome, &r.Status, &r.Body, &r.MessageID, &r.CreatedAt); err != nil {
		return nil, err
	}
	r.Channel = Channel(ch)
	return &r, nil
}

// lookup returns the record for key, or nil.
func (s *recordStore) lookup(ctx context.Context, key string) (*record, error) {
	r, err := scanRecord(s.pool.QueryRow(ctx,
		`SELECT `+recordColumns+` FROM idempotency_records WHERE idempotency_key = $1`, key))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("look up idempotency record: %w", err)
	}
	return r, nil
}

// insert writes rec if its key is free and reports whether it did. When the
// key is taken (possibly by a transaction that was still open: the INSERT
// waits on the unique index until it ends) it returns the existing record and
// false. Acceptance and the idempotency record are this one transaction, so
// neither can exist without the other.
func (s *recordStore) insert(ctx context.Context, rec record) (stored *record, inserted bool, err error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	row := tx.QueryRow(ctx, `
		INSERT INTO idempotency_records
		  (idempotency_key, channel, recipient, payload_hash, outcome, http_status, response_body, provider_msg_id, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb, $8, $9)
		ON CONFLICT (idempotency_key) DO NOTHING
		RETURNING `+recordColumns,
		rec.Key, string(rec.Channel), rec.Recipient, rec.Hash, rec.Outcome, rec.Status, rec.Body, rec.MessageID, rec.CreatedAt)
	stored, err = scanRecord(row)
	switch {
	case err == nil:
		inserted = true
	case errors.Is(err, pgx.ErrNoRows):
		stored, err = scanRecord(tx.QueryRow(ctx,
			`SELECT `+recordColumns+` FROM idempotency_records WHERE idempotency_key = $1`, rec.Key))
		if err != nil {
			return nil, false, fmt.Errorf("read conflicting record: %w", err)
		}
	default:
		return nil, false, fmt.Errorf("insert idempotency record: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, false, fmt.Errorf("commit: %w", err)
	}
	return stored, inserted, nil
}

// accepted lists accepted messages, oldest first.
func (s *recordStore) accepted(ctx context.Context, ch Channel, limit int) ([]*record, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+recordColumns+` FROM idempotency_records
		WHERE outcome = 'accepted' AND ($1 = '' OR channel = $1)
		ORDER BY created_at, idempotency_key
		LIMIT $2`, string(ch), limit)
	if err != nil {
		return nil, fmt.Errorf("list accepted messages: %w", err)
	}
	defer rows.Close()
	var out []*record
	for rows.Next() {
		r, err := scanRecord(rows)
		if err != nil {
			return nil, fmt.Errorf("scan record: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// counts returns the number of records per outcome.
func (s *recordStore) counts(ctx context.Context) (accepted, rejected int, err error) {
	err = s.pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE outcome = 'accepted'), count(*) FILTER (WHERE outcome = 'rejected')
		FROM idempotency_records`).Scan(&accepted, &rejected)
	if err != nil {
		return 0, 0, fmt.Errorf("count records: %w", err)
	}
	return accepted, rejected, nil
}

func (s *recordStore) reset(ctx context.Context) error {
	if _, err := s.pool.Exec(ctx, `TRUNCATE idempotency_records`); err != nil {
		return fmt.Errorf("truncate idempotency_records: %w", err)
	}
	return nil
}
