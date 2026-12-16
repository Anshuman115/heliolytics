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
		out = append(out, compactDay(r.DayKey, r.StartTime, r.Offsets, r.Values))
	}
	return out, nil
}

func (t *Tx) RecomputeTemperatureWear(ctx context.Context, from, to time.Time) (Mutation, error) {
	b := newMutation()
	rows, err := t.q.RefreshTemperatureWear(ctx, db.RefreshTemperatureWearParams{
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

// WearChangedMinutes lists the usable 0x01 minutes whose off-wrist flag differs
// from the stored row, so the upload can refresh the affected wear and rollups.
func (t *Tx) WearChangedMinutes(ctx context.Context, rows []health.ActivityMinute) ([]time.Time, error) {
	if len(rows) == 0 {
		return nil, nil
	}
	from := normInstant(rows[0].At)
	to := from.Add(time.Minute)
	for _, r := range rows[1:] {
		at := normInstant(r.At)
		if at.Before(from) {
			from = at
		}
		if end := at.Add(time.Minute); end.After(to) {
			to = end
		}
	}
	stored, err := t.q.ListActivityMinutesForWear(ctx, db.ListActivityMinutesForWearParams{
		FromAt: tsAt(from),
		ToAt:   tsAt(to),
	})
	if err != nil {
		return nil, err
	}
	was := make(map[time.Time]bool, len(stored))
	for _, r := range stored {
		was[r.SampledAt.Time] = r.OffWrist.Bool
	}
	var changed []time.Time
	for _, r := range rows {
		if r.Blank || r.OutOfRange {
			continue
		}
		at := normInstant(r.At)
		if before, seen := was[at]; seen && before == r.OffWrist {
			continue
		}
		changed = append(changed, at)
	}
	return changed, nil
}
