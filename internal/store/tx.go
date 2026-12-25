package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Anshuman115/heliolytics/internal/store/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	deadlockCode      = "40P01"
	queryCanceledCode = "57014"
	maxWriteAttempt   = 3
)

// Tx carries every operation that must run inside one database transaction.
type Tx struct {
	tx pgx.Tx
	q  *db.Queries
}

// WithTx runs fn in a read-write transaction holding the canonical lock, so
// every canonical writer is serialized. The lock does not cover TimescaleDB's
// compression jobs, so a write can still deadlock with one. PostgreSQL then
// rolls it back and fn runs again: fn must not keep state between runs.
// A wait for the lock that outlasts the statement timeout, as behind a long
// first upload, is a context.DeadlineExceeded.
func (s *Store) WithTx(ctx context.Context, fn func(*Tx) error) error {
	for attempt := 1; ; attempt++ {
		err := s.inTx(ctx, pgx.TxOptions{}, func(t *Tx) error {
			if err := t.q.LockCanonical(ctx); err != nil {
				var pgErr *pgconn.PgError
				if errors.As(err, &pgErr) && pgErr.Code == queryCanceledCode {
					return fmt.Errorf("wait for another save: %w", context.DeadlineExceeded)
				}
				return err
			}
			return fn(t)
		})
		var pgErr *pgconn.PgError
		if attempt == maxWriteAttempt || !errors.As(err, &pgErr) || pgErr.Code != deadlockCode {
			return err
		}
	}
}

func (s *Store) WithReadOnlyTx(ctx context.Context, fn func(*Tx) error) error {
	return s.inTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, fn)
}

func (s *Store) inTx(ctx context.Context, opts pgx.TxOptions, fn func(*Tx) error) error {
	tx, err := s.pool.BeginTx(ctx, opts)
	if err != nil {
		return err
	}
	committed := false
	defer func() {
		if committed {
			return
		}
		rollbackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(rollbackCtx)
	}()

	if err := fn(&Tx{tx: tx, q: db.New(tx)}); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	committed = true
	return nil
}
