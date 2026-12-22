package store

import (
	"context"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store/db"
)

func listSpO2(ctx context.Context, q *db.Queries, from, to time.Time) ([]health.SpO2Sample, error) {
	rows, err := q.ListSpo2Samples(ctx, db.ListSpo2SamplesParams{FromAt: tsAt(from), ToAt: tsAt(to)})
	if err != nil {
		return nil, err
	}
	out := make([]health.SpO2Sample, 0, len(rows))
	for _, r := range rows {
		out = append(out, health.SpO2Sample{
			At:     r.SampledAt.Time,
			Source: r.Source,
			Mode:   r.Mode,
			Pct:    int(r.Pct),
		})
	}
	return out, nil
}
