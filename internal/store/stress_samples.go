package store

import (
	"context"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store/db"
)

func listStress(ctx context.Context, q *db.Queries, from, to time.Time) ([]health.StressSample, error) {
	rows, err := q.ListStressSamples(ctx, db.ListStressSamplesParams{FromAt: tsAt(from), ToAt: tsAt(to)})
	if err != nil {
		return nil, err
	}
	out := make([]health.StressSample, 0, len(rows))
	for _, r := range rows {
		out = append(out, health.StressSample{At: r.SampledAt.Time, Stress: int(r.Stress)})
	}
	return out, nil
}
