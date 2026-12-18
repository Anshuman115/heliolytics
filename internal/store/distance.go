package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/Anshuman115/heliolytics/internal/distance"
	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store/db"
)

// ListDistanceMinutes returns served 0x58 minutes over the inclusive IST day
// range, oldest first.
func (s *Store) ListDistanceMinutes(ctx context.Context, fromDay, toDay time.Time) ([]distance.Minute, error) {
	rows, err := s.q.ListDistanceMinutesRange(ctx, db.ListDistanceMinutesRangeParams{
		FromDay: pgDate(health.DayOf(fromDay)),
		ToDay:   pgDate(health.DayOf(toDay)),
	})
	if err != nil {
		return nil, err
	}
	out := make([]distance.Minute, 0, len(rows))
	for _, r := range rows {
		out = append(out, distance.Minute{At: r.SampledAt.Time.UTC(), DistanceCm: int(r.DistanceCm)})
	}
	return out, nil
}

// ListDistanceWorkouts returns finished phone workouts overlapping [fromAt,
// toAt), with pauses and all samples in sequence order.
func (s *Store) ListDistanceWorkouts(ctx context.Context, fromAt, toAt time.Time) ([]distance.Workout, error) {
	rows, err := s.q.ListFinishedPhoneWorkoutsDistanceRange(ctx, db.ListFinishedPhoneWorkoutsDistanceRangeParams{
		ToAt:   tsAt(toAt),
		FromAt: tsAt(fromAt),
	})
	if err != nil {
		return nil, err
	}
	sampleRows, err := s.q.ListPhoneWorkoutDistanceSamplesRange(ctx, db.ListPhoneWorkoutDistanceSamplesRangeParams{
		ToAt:   tsAt(toAt),
		FromAt: tsAt(fromAt),
	})
	if err != nil {
		return nil, err
	}
	out := make([]distance.Workout, 0, len(rows))
	index := make(map[string]int, len(rows))
	for _, r := range rows {
		if !r.EndedAt.Valid {
			continue
		}
		pauses := []distance.Pause{}
		if len(r.Pauses) > 0 {
			if err := json.Unmarshal(r.Pauses, &pauses); err != nil {
				return nil, err
			}
			for i := range pauses {
				pauses[i].StartedAt = pauses[i].StartedAt.UTC()
				if pauses[i].EndedAt != nil {
					end := pauses[i].EndedAt.UTC()
					pauses[i].EndedAt = &end
				}
			}
		}
		index[r.ClientID] = len(out)
		out = append(out, distance.Workout{
			ID:        r.ID,
			StartedAt: r.StartedAt.Time.UTC(),
			EndedAt:   r.EndedAt.Time.UTC(),
			Pauses:    pauses,
			Samples:   make([]distance.Sample, 0),
		})
	}
	for _, r := range sampleRows {
		idx, ok := index[r.ClientID]
		if !ok {
			continue
		}
		out[idx].Samples = append(out[idx].Samples, distance.Sample{
			TS:        r.Ts.Time.UTC(),
			DistanceM: int4Val(r.DistanceM),
		})
	}
	return out, nil
}
