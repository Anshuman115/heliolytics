package ingest

import (
	"context"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/rollup"
	"github.com/Anshuman115/heliolytics/internal/store"
)

// UpdateProfile merges patch onto the singleton profile without clearing
// omitted fields. A formula or energy profile change recomputes every
// historical daily row in the same transaction.
func UpdateProfile(ctx context.Context, st *store.Store, patch store.ProfilePatch) error {
	return st.WithTx(ctx, func(tx *store.Tx) error {
		before, err := tx.GetProfile(ctx)
		if err != nil {
			return err
		}
		after := before.Apply(patch)
		now := time.Now()
		if patch.HeightCm.Set || patch.WeightKg.Set {
			after.BodyConfirmedAt = &now
		}
		if patch.ActivityLevel.Set {
			after.ActivityAnsweredAt = nil
			if after.ActivityLevel != nil {
				after.ActivityAnsweredAt = &now
			}
		}
		if err := tx.PutProfile(ctx, after); err != nil {
			return err
		}
		if !formulaChanged(before, after) {
			if before.VO2NotApplicable() != after.VO2NotApplicable() {
				today := health.DayOf(now)
				return tx.SaveHabitWeeks(ctx, today, today)
			}
			return nil
		}
		first, _, err := tx.CanonicalDayBounds(ctx)
		if err != nil || first == nil {
			return err
		}
		return rollup.Run(ctx, tx, rollup.RunInput{TouchedDays: []time.Time{*first}})
	})
}

func formulaChanged(before, after store.Profile) bool {
	return !sameDate(before.BirthDate, after.BirthDate) || !sameText(before.Sex, after.Sex) ||
		!sameFloat(before.WeightKg, after.WeightKg) || !sameFloat(before.HeightCm, after.HeightCm) ||
		!sameInt(before.MaxHR, after.MaxHR)
}

func sameDate(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Year() == b.Year() && a.Month() == b.Month() && a.Day() == b.Day()
}

func sameText(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func sameFloat(a, b *float64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func sameInt(a, b *int) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}
