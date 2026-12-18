package ingest

import (
	"context"
	"time"

	"github.com/Anshuman115/heliolytics/internal/rollup"
	"github.com/Anshuman115/heliolytics/internal/store"
)

func runActivityDays(ctx context.Context, tx *store.Tx, days []time.Time) error {
	return rollup.Run(ctx, tx, rollup.RunInput{TouchedDays: days})
}

// UpdateActivity trims an activity and reruns the rollup for the old and new days.
func UpdateActivity(ctx context.Context, st *store.Store, id string, start, end, now time.Time) error {
	return st.WithTx(ctx, func(tx *store.Tx) error {
		days, err := tx.PutActivityEdit(ctx, id, start, end, now)
		if err != nil {
			return err
		}
		return runActivityDays(ctx, tx, days)
	})
}

// DeleteActivity soft deletes an activity and reruns the rollup for its days.
func DeleteActivity(ctx context.Context, st *store.Store, id string, now time.Time) error {
	return st.WithTx(ctx, func(tx *store.Tx) error {
		days, err := tx.DeleteActivity(ctx, id, now)
		if err != nil {
			return err
		}
		return runActivityDays(ctx, tx, days)
	})
}

// RestoreActivity clears a soft delete and reruns the rollup for its days.
func RestoreActivity(ctx context.Context, st *store.Store, id string, now time.Time) error {
	return st.WithTx(ctx, func(tx *store.Tx) error {
		days, err := tx.RestoreActivity(ctx, id, now)
		if err != nil {
			return err
		}
		return runActivityDays(ctx, tx, days)
	})
}

// KeepActivity marks an auto activity as a kept workout and reruns its days.
func KeepActivity(ctx context.Context, st *store.Store, id string, now time.Time) error {
	return st.WithTx(ctx, func(tx *store.Tx) error {
		days, err := tx.KeepActivity(ctx, id, now)
		if err != nil {
			return err
		}
		return runActivityDays(ctx, tx, days)
	})
}

func CreateManualWorkout(ctx context.Context, st *store.Store, workout store.ManualWorkout, now time.Time) (store.ManualWorkout, error) {
	err := st.WithTx(ctx, func(tx *store.Tx) error {
		if err := tx.InsertManualWorkout(ctx, workout); err != nil {
			return err
		}
		return runActivityDays(ctx, tx, workout.Days())
	})
	if err != nil {
		return store.ManualWorkout{}, err
	}
	return workout, nil
}

func DismissWorkoutSuggestion(ctx context.Context, st *store.Store, id string, now time.Time) error {
	return st.WithTx(ctx, func(tx *store.Tx) error {
		return tx.DismissWorkoutSuggestion(ctx, id, now)
	})
}
