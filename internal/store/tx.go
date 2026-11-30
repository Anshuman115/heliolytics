package store

import (
	"context"
	"time"

	"github.com/Anshuman115/heliolytics/internal/store/db"
	"github.com/jackc/pgx/v5"
)

// Tx carries every operation that must run inside one database transaction.
type Tx struct {
	tx pgx.Tx
	q  *db.Queries
}

// WithTx runs fn in a read-write transaction holding the canonical lock, so
// every canonical writer is serialized.
func (s *Store) WithTx(ctx context.Context, fn func(*Tx) error) error {
	return s.inTx(ctx, pgx.TxOptions{}, func(t *Tx) error {
		if err := t.q.LockCanonical(ctx); err != nil {
			return err
		}
		return fn(t)
	})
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
