package delivery

import (
	"context"
	"errors"
	"sync/atomic"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Reservation is the single-use outcome of a successful pre-send: the row is
// in_flight and attempt AttemptNo is recorded, but no HTTP request exists
// yet. Exactly one of Start and Undo settles it:
//   - Start, called immediately before the HTTP request, makes the attempt
//     final (its result is then recorded by Finish);
//   - Undo takes the attempt back because the request will never start.
//
// Whichever comes first wins; the other one reports that the reservation is
// already settled. Start and Undo may race from different goroutines.
type Reservation struct {
	Delivery  Delivery
	AttemptNo int
	state     atomic.Int32
}

const (
	reserved int32 = iota
	started
	undone
)

var (
	// ErrAlreadyStarted: Undo was called after Start; the request may have
	// reached the provider, so the attempt must not be taken back.
	ErrAlreadyStarted = errors.New("delivery: reservation already started")
	// ErrAlreadyUndone: Undo was called twice.
	ErrAlreadyUndone = errors.New("delivery: reservation already undone")
)

func newReservation(d Delivery, attemptNo int) *Reservation {
	return &Reservation{Delivery: d, AttemptNo: attemptNo}
}

// Start marks the reservation as started. It returns false if it was already
// settled; the caller must then not send.
func (r *Reservation) Start() bool { return r.state.CompareAndSwap(reserved, started) }

// Undo takes the attempt back (see takeBack). It settles the reservation
// before touching the database, so a Start racing with it fails; if the
// database step then fails, the reservation stays settled and the row comes
// back when its lease expires, as an ambiguous attempt (D-17 over-count).
func (r *Reservation) Undo(ctx context.Context, pool *pgxpool.Pool) (UndoOutcome, error) {
	if !r.state.CompareAndSwap(reserved, undone) {
		if r.state.Load() == started {
			return UndoOutcome{}, ErrAlreadyStarted
		}
		return UndoOutcome{}, ErrAlreadyUndone
	}
	return takeBack(ctx, pool, r.Delivery, r.AttemptNo)
}
