package store

import (
	"context"
	"errors"
	"net/url"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/testutil"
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

func TestWithTxRunsAgainAfterADeadlock(t *testing.T) {
	const deadlock = `DO $$ BEGIN RAISE EXCEPTION 'deadlock detected' USING ERRCODE = '40P01'; END $$`
	const otherError = `DO $$ BEGIN RAISE EXCEPTION 'boom' USING ERRCODE = 'P0001'; END $$`
	cases := []struct {
		name     string
		sql      string
		failures int
		runs     int
		rows     int64
	}{
		{"one deadlock", deadlock, 1, 2, 1},
		{"deadlock every time", deadlock, maxWriteAttempt, maxWriteAttempt, 0},
		{"another error", otherError, 1, 1, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := newTestStore(t)
			ctx := context.Background()
			runs := 0
			err := st.WithTx(ctx, func(tx *Tx) error {
				runs++
				if _, err := tx.tx.Exec(ctx,
					`INSERT INTO coverage (type_code, data_through) VALUES ('0x13', now())`); err != nil {
					return err
				}
				if runs <= tc.failures {
					_, err := tx.tx.Exec(ctx, tc.sql)
					return err
				}
				return nil
			})
			if runs != tc.runs || (err == nil) != (tc.rows == 1) {
				t.Fatalf("runs = %d err = %v, want %d runs", runs, err, tc.runs)
			}
			if n := countRows(t, st, "coverage"); n != tc.rows {
				t.Fatalf("coverage rows = %d, want %d", n, tc.rows)
			}
		})
	}
}

func TestWithTxTimesOutBehindALongSave(t *testing.T) {
	dsn := testutil.NewDB(t)
	ctx := context.Background()
	open := func(dsn string) *Store {
		st, err := New(ctx, dsn)
		if err != nil {
			t.Fatalf("open store: %v", err)
		}
		t.Cleanup(st.Close)
		return st
	}
	target, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("parse dsn: %v", err)
	}
	query := target.Query()
	query.Set("statement_timeout", "100")
	target.RawQuery = query.Encode()
	long, waiting := open(dsn), open(target.String())

	ran := false
	if err := long.WithTx(ctx, func(*Tx) error {
		err := waiting.WithTx(ctx, func(*Tx) error {
			ran = true
			return nil
		})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("err = %v, want a deadline", err)
		}
		return nil
	}); err != nil {
		t.Fatalf("long save: %v", err)
	}
	if ran {
		t.Fatal("the second save ran without the lock")
	}
	if err := waiting.WithTx(ctx, func(*Tx) error { return nil }); err != nil {
		t.Fatalf("save after the lock is free: %v", err)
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
