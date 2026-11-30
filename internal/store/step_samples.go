package store

import (
	"context"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store/db"
)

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
