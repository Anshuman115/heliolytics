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

// ListDistanceWorkouts returns served finished phone workouts overlapping
// [fromAt, toAt), with pauses and all samples in sequence order.
func (s *Store) ListDistanceWorkouts(ctx context.Context, fromAt, toAt time.Time) ([]distance.Workout, error) {
	served, err := s.ListServedActivities(ctx, fromAt, toAt)
	if err != nil {
		return nil, err
	}
	out := make([]distance.Workout, 0, len(served))
	index := make(map[string]int, len(served))
	ids := make([]string, 0, len(served))
	for _, activity := range served {
		if activity.Origin != ActivityOriginPhone {
			continue
		}
		pauses := []health.Pause{}
		if len(activity.Pauses) > 0 {
			if err := json.Unmarshal(activity.Pauses, &pauses); err != nil {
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
		index[activity.ID] = len(out)
		out = append(out, distance.Workout{
			ID:        activity.ID,
			StartedAt: activity.Row.StartedAt.UTC(),
			EndedAt:   activity.Row.EndedAt.UTC(),
			Pauses:    pauses,
			Samples:   make([]distance.Sample, 0),
		})
		ids = append(ids, activity.ID)
	}
	if len(ids) == 0 {
		return out, nil
	}
	sampleRows, err := s.q.ListPhoneWorkoutDistanceSamplesByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, r := range sampleRows {
		idx, ok := index[r.ID]
		if !ok {
			continue
		}
		out[idx].Samples = append(out[idx].Samples, distance.Sample{
			TS: r.Ts.Time.UTC(), DistanceM: int4Val(r.DistanceM),
		})
	}
	return out, nil
}
