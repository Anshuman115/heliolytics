package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestWithTxRollsBackOnError(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	wantErr := errors.New("boom")

	err := st.WithTx(ctx, func(tx *Tx) error {
		if _, err := tx.tx.Exec(ctx,
			`INSERT INTO coverage (type_code, data_through) VALUES ('0x13', now())`); err != nil {
			return err
		}
		return wantErr
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want the callback error", err)
	}
	if n := countRows(t, st, "coverage"); n != 0 {
		t.Fatalf("coverage rows after rollback = %d, want 0", n)
	}
}

func TestWithTxCommitsOnSuccess(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()

	if err := st.WithTx(ctx, func(tx *Tx) error {
		_, err := tx.tx.Exec(ctx,
			`INSERT INTO coverage (type_code, data_through) VALUES ('0x13', now())`)
		return err
	}); err != nil {
		t.Fatalf("WithTx: %v", err)
	}
	if n := countRows(t, st, "coverage"); n != 1 {
		t.Fatalf("coverage rows after commit = %d, want 1", n)
	}
}

func TestWithTxPreservesPanic(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()

	panicked := func() (recovered bool) {
		defer func() { recovered = recover() != nil }()
		_ = st.WithTx(ctx, func(tx *Tx) error {
			if _, err := tx.tx.Exec(ctx,
				`INSERT INTO coverage (type_code, data_through) VALUES ('0x13', now())`); err != nil {
				return err
			}
			panic("boom")
		})
		return false
	}()
	if !panicked {
		t.Fatal("panic did not propagate out of WithTx")
	}
	if n := countRows(t, st, "coverage"); n != 0 {
		t.Fatalf("coverage rows after panic = %d, want 0", n)
	}
}

func TestWithTxSerializesWriters(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()

	secondEntered := make(chan struct{})
	secondDone := make(chan error, 1)
	err := st.WithTx(ctx, func(*Tx) error {
		go func() {
			secondDone <- st.WithTx(ctx, func(*Tx) error {
				close(secondEntered)
				return nil
			})
		}()
		select {
		case <-secondEntered:
			return errors.New("second writer entered while the first held the lock")
		case <-time.After(300 * time.Millisecond):
			return nil
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-secondDone:
		if err != nil {
			t.Fatalf("second writer: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("second writer did not run after the first released the lock")
	}
}

func TestWithTxReleasesLockAfterRollback(t *testing.T) {
	st := newTestStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	wantErr := errors.New("boom")

	if err := st.WithTx(ctx, func(*Tx) error { return wantErr }); !errors.Is(err, wantErr) {
		t.Fatalf("first WithTx err = %v, want the callback error", err)
	}
	var held int
	if err := st.pool.QueryRow(ctx,
		`SELECT count(*) FROM pg_locks
		 WHERE locktype = 'advisory' AND granted AND classid = 72651019 AND objid = 1
		   AND database = (SELECT oid FROM pg_database WHERE datname = current_database())`).Scan(&held); err != nil {
		t.Fatalf("count advisory locks: %v", err)
	}
	if held != 0 {
		t.Fatalf("advisory locks held after rollback = %d, want 0", held)
	}
	if err := st.WithTx(ctx, func(tx *Tx) error {
		_, err := tx.tx.Exec(ctx,
			`INSERT INTO coverage (type_code, data_through) VALUES ('0x13', now())`)
		return err
	}); err != nil {
		t.Fatalf("second WithTx after rollback: %v", err)
	}
	if n := countRows(t, st, "coverage"); n != 1 {
		t.Fatalf("coverage rows after second WithTx = %d, want 1", n)
	}
}

func TestWithReadOnlyTxRejectsWrites(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	err := st.WithReadOnlyTx(ctx, func(tx *Tx) error {
		_, err := tx.tx.Exec(ctx,
			`INSERT INTO coverage (type_code, data_through) VALUES ('0x13', now())`)
		return err
	})
	if err == nil {
		t.Fatal("read-only transaction accepted a write")
	}
}
