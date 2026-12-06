package dispatch

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// LockNamespace is the first key of the per-channel advisory locks
// (ARCHITECTURE §7.1); the second key is the channel's lockKey.
const LockNamespace = 73501

func lockKey(channel string) (int32, error) {
	switch channel {
	case "sms":
		return 1, nil
	case "email":
		return 2, nil
	default:
		return 0, fmt.Errorf("unknown channel %q", channel)
	}
}

var errLockLost = errors.New("dispatch lock lost")

// ApplicationName is what the lock connection reports in pg_stat_activity, so
// the lock owner can be found from pg_locks (Phase 6 health endpoint). It is
// cut to PostgreSQL's 63-byte limit.
func ApplicationName(workerID, channel string) string {
	name := "scc-worker " + channel + " " + workerID
	if len(name) > 63 {
		name = name[:63]
	}
	return name
}

// tryLock opens a dedicated connection (outside the pool: a pooled
// connection could be handed to other work or closed, silently dropping a
// session lock) and tries to take the channel's advisory lock on it. It
// returns nil when another session holds the lock.
func tryLock(ctx context.Context, dbURL, workerID, channel string) (*pgx.Conn, error) {
	key, err := lockKey(channel)
	if err != nil {
		return nil, err
	}
	cfg, err := pgx.ParseConfig(dbURL)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}
	cfg.RuntimeParams["application_name"] = ApplicationName(workerID, channel)
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("open lock connection: %w", err)
	}
	var got bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1, $2)`, LockNamespace, key).Scan(&got); err != nil {
		_ = conn.Close(ctx)
		return nil, fmt.Errorf("try advisory lock: %w", err)
	}
	if !got {
		_ = conn.Close(ctx)
		return nil, nil
	}
	return conn, nil
}

// stillHeld asks the lock session whether it still holds the lock. It fails
// when the session is gone or does not answer in time.
func stillHeld(ctx context.Context, conn *pgx.Conn, channel string) error {
	key, err := lockKey(channel)
	if err != nil {
		return err
	}
	var held bool
	err = conn.QueryRow(ctx, `
		SELECT EXISTS (
		  SELECT 1 FROM pg_locks
		  WHERE locktype = 'advisory' AND pid = pg_backend_pid() AND granted
		    AND classid = $1 AND objid = $2 AND objsubid = 2)`, LockNamespace, key).Scan(&held)
	if err != nil {
		return fmt.Errorf("heartbeat: %w", err)
	}
	if !held {
		return errors.New("heartbeat: advisory lock no longer held by this session")
	}
	return nil
}

func unlock(ctx context.Context, conn *pgx.Conn, channel string) {
	if key, err := lockKey(channel); err == nil && !conn.IsClosed() {
		_, _ = conn.Exec(ctx, `SELECT pg_advisory_unlock($1, $2)`, LockNamespace, key)
	}
	_ = conn.Close(ctx)
}

// session is the dedicated connection that holds the channel's advisory lock.
// The claim and pre-send transactions run on it (ARCHITECTURE §7.1, B1): a
// session-level advisory lock is released only when the session ends, so a
// transaction that commits on this session committed while the lock was held,
// and once another worker has taken the lock, no transaction can commit here
// any more. pgx connections are not safe for concurrent use, so a one-slot
// semaphore serialises the dispatch loop's transactions and the heartbeat.
type session struct {
	conn *pgx.Conn
	slot chan struct{}
}

func newSession(conn *pgx.Conn) *session {
	return &session{conn: conn, slot: make(chan struct{}, 1)}
}

func (s *session) acquire(ctx context.Context) error {
	select {
	case s.slot <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *session) release() { <-s.slot }

// Begin implements delivery.DB. The transaction holds the session until it
// commits or rolls back.
func (s *session) Begin(ctx context.Context) (pgx.Tx, error) {
	if err := s.acquire(ctx); err != nil {
		return nil, fmt.Errorf("lock session busy: %w", err)
	}
	tx, err := s.conn.Begin(ctx)
	if err != nil {
		s.release()
		return nil, err
	}
	return &sessionTx{Tx: tx, release: sync.OnceFunc(s.release)}, nil
}

// closed reports whether the session is gone; pgx closes a connection after
// a network error, a server-side termination or a cancelled query.
func (s *session) closed() bool { return s.conn.IsClosed() }

// heartbeat checks the lock, waiting at most timeout for the session and then
// at most timeout for the check. A session that stays busy is not a lost
// one: the transaction holding it either commits, which proves the lock, or
// fails and closes the session, which the dispatch loop reports as a lost
// lock.
func (s *session) heartbeat(ctx context.Context, channel string, timeout time.Duration) (busy bool, err error) {
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	acquired := s.acquire(waitCtx) == nil
	cancel()
	if !acquired {
		return true, nil
	}
	defer s.release()
	checkCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return false, stillHeld(checkCtx, s.conn, channel)
}

type sessionTx struct {
	pgx.Tx
	release func()
}

func (t *sessionTx) Commit(ctx context.Context) error {
	defer t.release()
	return t.Tx.Commit(ctx)
}

func (t *sessionTx) Rollback(ctx context.Context) error {
	defer t.release()
	return t.Tx.Rollback(ctx)
}

// LockOwner returns the application_name of the session that holds the
// channel's advisory lock in the current database (see ApplicationName), or
// "" when nobody does. Advisory locks are per database, pg_locks is not.
func LockOwner(ctx context.Context, q interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}, channel string) (string, error) {
	key, err := lockKey(channel)
	if err != nil {
		return "", err
	}
	var name *string
	err = q.QueryRow(ctx, `
		SELECT a.application_name
		FROM pg_locks l JOIN pg_stat_activity a ON a.pid = l.pid
		WHERE l.locktype = 'advisory' AND l.granted
		  AND l.database = (SELECT oid FROM pg_database WHERE datname = current_database())
		  AND l.classid = $1 AND l.objid = $2 AND l.objsubid = 2
		LIMIT 1`, LockNamespace, key).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("lock owner: %w", err)
	}
	if name == nil {
		return "", nil
	}
	return *name, nil
}
