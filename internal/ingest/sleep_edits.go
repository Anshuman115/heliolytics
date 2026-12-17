package ingest

import (
	"context"
	"time"

	"github.com/Anshuman115/heliolytics/internal/rollup"
	"github.com/Anshuman115/heliolytics/internal/store"
)

// UpdateSleep trims a session and reruns the rollup from the first day it
// touches in the same transaction.
func UpdateSleep(ctx context.Context, st *store.Store, id string, start, end, now time.Time) (store.SleepView, error) {
	var view store.SleepView
	err := st.WithTx(ctx, func(tx *store.Tx) error {
		day, err := tx.PutSleepEdit(ctx, id, start, end, now)
		if err != nil {
			return err
		}
		if err := rollup.Run(ctx, tx, rollup.RunInput{TouchedDays: []time.Time{day}}); err != nil {
			return err
		}
		got, err := tx.GetSleepView(ctx, id)
		if err != nil {
			return err
		}
		if got == nil {
			return store.ErrSleepNotFound
		}
		view = *got
		return nil
	})
	return view, err
}

// DeleteSleep soft deletes a session and reruns the rollup from its first day.
func DeleteSleep(ctx context.Context, st *store.Store, id string, now time.Time) error {
	return st.WithTx(ctx, func(tx *store.Tx) error {
		day, err := tx.DeleteSleep(ctx, id, now)
		if err != nil {
			return err
		}
		return rollup.Run(ctx, tx, rollup.RunInput{TouchedDays: []time.Time{day}})
	})
}

// RestoreSleep clears a soft delete and reruns the rollup from its first day.
func RestoreSleep(ctx context.Context, st *store.Store, id string, now time.Time) error {
	return st.WithTx(ctx, func(tx *store.Tx) error {
		day, err := tx.RestoreSleep(ctx, id, now)
		if err != nil {
			return err
		}
		return rollup.Run(ctx, tx, rollup.RunInput{TouchedDays: []time.Time{day}})
	})
}
