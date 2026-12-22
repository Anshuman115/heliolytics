package store

import (
	"context"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store/db"
)

func listHRV(ctx context.Context, q *db.Queries, from, to time.Time) ([]health.HRVSample, error) {
	rows, err := q.ListHrvSamples(ctx, db.ListHrvSamplesParams{FromAt: tsAt(from), ToAt: tsAt(to)})
	if err != nil {
		return nil, err
	}
	out := make([]health.HRVSample, 0, len(rows))
	for _, r := range rows {
		out = append(out, health.HRVSample{At: r.SampledAt.Time, RMSSDMS: r.Rmssd})
	}
	return out, nil
}
