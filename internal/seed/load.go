package seed

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrAlreadySeeded is returned by Load when users already exist and Reset is false.
var ErrAlreadySeeded = errors.New("database already contains users; use reset to reload")

// LoadOptions controls Load.
type LoadOptions struct {
	// Reset truncates customer data and everything that references it
	// (campaigns, deliveries, attempts, LLM calls) before loading.
	Reset bool
}

// Load writes ds into the application database in a single transaction.
func Load(ctx context.Context, pool *pgxpool.Pool, ds Dataset, opts LoadOptions) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if opts.Reset {
		// TRUNCATE does not fire the row-level delete guard on deliveries.
		if _, err := tx.Exec(ctx, `TRUNCATE delivery_attempts, deliveries, llm_calls, campaigns,
			events, user_consents, users, cities RESTART IDENTITY`); err != nil {
			return fmt.Errorf("reset: %w", err)
		}
	} else {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users)`).Scan(&exists); err != nil {
			return fmt.Errorf("check existing data: %w", err)
		}
		if exists {
			return ErrAlreadySeeded
		}
	}

	if err := copyRows(ctx, tx, "cities", []string{"code", "name"}, len(ds.Cities), func(i int) []any {
		c := ds.Cities[i]
		return []any{c.Code, c.Name}
	}); err != nil {
		return err
	}

	if err := copyRows(ctx, tx, "users",
		[]string{"id", "first_name", "last_name", "email", "phone", "city_code", "language", "created_at", "updated_at"},
		len(ds.Users), func(i int) []any {
			u := ds.Users[i]
			return []any{u.ID, u.FirstName, u.LastName, u.Email, u.Phone, u.CityCode, u.Language, u.CreatedAt, u.CreatedAt}
		}); err != nil {
		return err
	}
	// Users were inserted with explicit ids; move the sequence past them.
	if _, err := tx.Exec(ctx, `SELECT setval('users_id_seq', GREATEST((SELECT max(id) FROM users), 1))`); err != nil {
		return fmt.Errorf("advance users sequence: %w", err)
	}

	if err := copyRows(ctx, tx, "user_consents", []string{"user_id", "channel", "status", "updated_at"},
		len(ds.Consents), func(i int) []any {
			c := ds.Consents[i]
			return []any{c.UserID, c.Channel, c.Status, c.UpdatedAt}
		}); err != nil {
		return err
	}

	if err := copyRows(ctx, tx, "events", []string{"user_id", "type", "amount", "occurred_at"},
		len(ds.Events), func(i int) []any {
			e := ds.Events[i]
			return []any{e.UserID, e.Type, e.Amount, e.OccurredAt}
		}); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

func copyRows(ctx context.Context, tx pgx.Tx, table string, cols []string, n int, row func(int) []any) error {
	copied, err := tx.CopyFrom(ctx, pgx.Identifier{table}, cols, pgx.CopyFromSlice(n, func(i int) ([]any, error) {
		return row(i), nil
	}))
	if err != nil {
		return fmt.Errorf("copy %s: %w", table, err)
	}
	if int(copied) != n {
		return fmt.Errorf("copy %s: wrote %d of %d rows", table, copied, n)
	}
	return nil
}
