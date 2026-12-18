package ingest

import (
	"context"
	"time"

	"github.com/Anshuman115/heliolytics/internal/rollup"
	"github.com/Anshuman115/heliolytics/internal/store"
)

// SavePhoneWorkout stores a snapshot and reruns affected finished days in the
// same transaction.
func SavePhoneWorkout(ctx context.Context, st *store.Store, in store.PhoneWorkoutWrite, now time.Time) (store.PhoneWorkout, error) {
	var saved store.PhoneWorkout
	err := st.WithTx(ctx, func(tx *store.Tx) error {
		result, err := tx.SavePhoneWorkout(ctx, in, now)
		if err != nil {
			return err
		}
		if result.Changed {
			if err := rollup.Run(ctx, tx, rollup.RunInput{TouchedDays: result.Days}); err != nil {
				return err
			}
		}
		saved = result.Workout
		return nil
	})
	return saved, err
}
