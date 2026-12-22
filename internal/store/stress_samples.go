package store

import (
	"context"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store/db"
)

func (s *Store) ListStressSpots(ctx context.Context, from, to time.Time) ([]health.StressSample, error) {
	return listStressSource(ctx, s.q, from, to, health.TypeStressSpot)
}

func listStress(ctx context.Context, q *db.Queries, from, to time.Time) ([]health.StressSample, error) {
	return listStressSource(ctx, q, from, to, health.TypeStress)
}

func listStressSource(ctx context.Context, q *db.Queries, from, to time.Time, source string) ([]health.StressSample, error) {
	rows, err := q.ListStressSamples(ctx, db.ListStressSamplesParams{FromAt: tsAt(from), ToAt: tsAt(to), Source: source})
	if err != nil {
		return nil, err
	}
	out := make([]health.StressSample, 0, len(rows))
	for _, r := range rows {
		out = append(out, health.StressSample{At: r.SampledAt.Time, Source: source, Stress: int(r.Stress)})
	}
	return out, nil
}
