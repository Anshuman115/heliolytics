package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/Anshuman115/heliolytics/internal/activitydetail"
)

// MostSteps returns the earliest day with the most steps, false without a day
// over 0.
func (s *Store) MostSteps(ctx context.Context) (string, int, bool, error) {
	row, err := s.q.GetMostStepsDay(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", 0, false, nil
	}
	if err != nil {
		return "", 0, false, err
	}
	return dayKeyOf(row.DayKey), int(row.Steps), true, nil
}

// PhoneDistanceSamples returns every sample of the phone workouts with ids, by
// workout id.
func (s *Store) PhoneDistanceSamples(ctx context.Context, ids []string) (map[string][]activitydetail.TrackSample, error) {
	rows, err := s.q.ListPhoneWorkoutDistanceSamplesByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make(map[string][]activitydetail.TrackSample, len(ids))
	for _, r := range rows {
		out[r.ID] = append(out[r.ID], activitydetail.TrackSample{At: r.Ts.Time.UTC(), DistanceM: int4Val(r.DistanceM)})
	}
	return out, nil
}
