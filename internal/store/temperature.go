package store

import (
	"context"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store/db"
)

func listTemperature(ctx context.Context, q *db.Queries, from, to time.Time) ([]TemperatureReadRow, error) {
	rows, err := q.ListTemperatureSamples(ctx, db.ListTemperatureSamplesParams{
		FromAt: tsAt(from),
		ToAt:   tsAt(to),
	})
	if err != nil {
		return nil, err
	}
	out := make([]TemperatureReadRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, TemperatureReadRow{
			At:      r.SampledAt.Time,
			CentiC:  int(r.CentiC),
			OnWrist: r.OnWrist,
		})
	}
	return out, nil
}

func (s *Store) ListTemperatureCompact(ctx context.Context, from, to string) ([]CompactDay, error) {
	fromAt, toAt, err := dayRange(from, to)
	if err != nil {
		return nil, err
	}
	rows, err := s.q.TemperatureCompact(ctx, db.TemperatureCompactParams{FromAt: tsAt(fromAt), ToAt: tsAt(toAt)})
	if err != nil {
		return nil, err
	}
	out := make([]CompactDay, 0, len(rows))
	for _, r := range rows {
		out = append(out, CompactDay{
			DayKey:    r.DayKey.Time.Format(health.DateLayout),
			StartTime: r.StartTime.Time,
			Offsets:   r.Offsets,
			Values:    r.Values,
		})
	}
	return out, nil
}

func (t *Tx) RecomputeTemperatureWearProxy(ctx context.Context, from, to time.Time) (Mutation, error) {
	b := newMutation()
	rows, err := t.q.RefreshTemperatureWearProxy(ctx, db.RefreshTemperatureWearProxyParams{
		FromAt: tsAt(from),
		ToAt:   tsAt(to),
	})
	if err != nil {
		return Mutation{}, err
	}
	for _, r := range rows {
		b.addPoint(r.SampledAt.Time)
	}
	return b.result(), nil
}
