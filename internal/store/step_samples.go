package store

import (
	"context"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store/db"
)

// ListStepMinutes returns eligible minutes in [from, to), oldest first.
func (s *Store) ListStepMinutes(ctx context.Context, from, to time.Time) ([]health.StepSample, error) {
	return listSteps(ctx, s.q, from, to)
}

// WorkoutSteps sums the stored step minutes inside each workout with a strap
// record that has no total of its own, keyed by activity id. The strap sends a
// total only for some sports, such as walks and runs. A workout without a
// stored minute is absent, so it stays unknown and not zero.
func (s *Store) WorkoutSteps(ctx context.Context, activities ...ServedActivity) (map[string]int, error) {
	var params db.SumStepsInWindowsParams
	for _, activity := range activities {
		row := activity.Row
		_, hasStrap := activity.StrapRow()
		if !hasStrap || row.Kind != health.KindWorkout || row.Steps != nil {
			continue
		}
		params.Ids = append(params.Ids, activity.ID)
		params.FromAt = append(params.FromAt, tsAt(row.StartedAt))
		params.ToAt = append(params.ToAt, tsAt(row.EndedAt))
	}
	if len(params.Ids) == 0 {
		return nil, nil
	}
	rows, err := s.q.SumStepsInWindows(ctx, params)
	if err != nil {
		return nil, err
	}
	out := make(map[string]int, len(rows))
	for _, r := range rows {
		out[r.ID] = int(r.Steps)
	}
	return out, nil
}

func listSteps(ctx context.Context, q *db.Queries, from, to time.Time) ([]health.StepSample, error) {
	rows, err := q.ListStepSamples(ctx, db.ListStepSamplesParams{FromAt: tsAt(from), ToAt: tsAt(to)})
	if err != nil {
		return nil, err
	}
	out := make([]health.StepSample, 0, len(rows))
	for _, r := range rows {
		out = append(out, health.StepSample{At: r.SampledAt.Time, Steps: int(r.Steps)})
	}
	return out, nil
}
