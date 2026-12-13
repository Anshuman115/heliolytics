package store

import (
	"context"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store/db"
)

type HeartRateMinuteMean struct {
	MinuteAt time.Time
	Source   string
	BPM      int
}

func listHeartRate(ctx context.Context, q *db.Queries, from, to time.Time) ([]health.HeartRateSample, error) {
	rows, err := q.ListHeartRateSamples(ctx, db.ListHeartRateSamplesParams{
		FromAt: tsAt(from),
		ToAt:   tsAt(to),
	})
	if err != nil {
		return nil, err
	}
	out := make([]health.HeartRateSample, 0, len(rows))
	for _, r := range rows {
		out = append(out, health.HeartRateSample{At: r.SampledAt.Time, Source: r.Source, BPM: int(r.Bpm)})
	}
	return out, nil
}

func (s *Store) ListHighResolutionHeartRate(ctx context.Context, from, to time.Time) ([]health.HeartRateSample, error) {
	rows, err := s.q.ListHighResolutionHeartRate(ctx, db.ListHighResolutionHeartRateParams{
		FromAt: tsAt(from),
		ToAt:   tsAt(to),
	})
	if err != nil {
		return nil, err
	}
	out := make([]health.HeartRateSample, 0, len(rows))
	for _, r := range rows {
		out = append(out, health.HeartRateSample{
			At: r.SampledAt.Time.UTC(), Source: r.Source, BPM: int(r.Bpm),
			TZQuarterHours: int8(r.TzQuarterHours.Int16),
		})
	}
	return out, nil
}

func (s *Store) ListIntensityHeartRate(ctx context.Context, from, to time.Time) ([]HeartRateMinuteMean, error) {
	return listIntensityHeartRate(ctx, s.q, from, to)
}

func (t *Tx) ListIntensityHeartRate(ctx context.Context, from, to time.Time) ([]HeartRateMinuteMean, error) {
	return listIntensityHeartRate(ctx, t.q, from, to)
}

func listIntensityHeartRate(ctx context.Context, q *db.Queries, from, to time.Time) ([]HeartRateMinuteMean, error) {
	rows, err := listHeartRateMinuteMean(ctx, q, from, to)
	if err != nil {
		return nil, err
	}
	out := rows[:0]
	for _, r := range rows {
		if n := len(out); n > 0 && r.MinuteAt.Equal(out[n-1].MinuteAt) {
			if intensityPriority(r.Source) > intensityPriority(out[n-1].Source) {
				out[n-1] = r
			}
			continue
		}
		out = append(out, r)
	}
	return out, nil
}

// intensityPriority ranks the one-source-per-minute choices for calories and
// intensity: higher wins.
func intensityPriority(source string) int {
	switch source {
	case health.TypeHRBlocks:
		return 3
	case health.TypeHRFlatOlder:
		return 2
	case health.TypeHRFlat:
		return 1
	default:
		return 0
	}
}

func (s *Store) ListHeartRateMinuteMean(ctx context.Context, from, to time.Time) ([]HeartRateMinuteMean, error) {
	return listHeartRateMinuteMean(ctx, s.q, from, to)
}

func (t *Tx) ListHeartRateMinuteMean(ctx context.Context, from, to time.Time) ([]HeartRateMinuteMean, error) {
	return listHeartRateMinuteMean(ctx, t.q, from, to)
}

func listHeartRateMinuteMean(ctx context.Context, q *db.Queries, from, to time.Time) ([]HeartRateMinuteMean, error) {
	if !to.After(from) {
		return []HeartRateMinuteMean{}, nil
	}
	rows, err := q.ListHeartRateMinuteMean(ctx, db.ListHeartRateMinuteMeanParams{
		FromAt: tsAt(from),
		ToAt:   tsAt(to),
	})
	if err != nil {
		return nil, err
	}
	out := make([]HeartRateMinuteMean, 0, len(rows))
	for _, r := range rows {
		out = append(out, HeartRateMinuteMean{
			MinuteAt: r.MinuteAt.Time.UTC(),
			Source:   r.Source,
			BPM:      int(r.Bpm),
		})
	}
	return out, nil
}

func (s *Store) ListHeartRateSamplesCompact(ctx context.Context, from, to string) ([]CompactDay, error) {
	fromAt, toAt, err := dayRange(from, to)
	if err != nil {
		return nil, err
	}
	rows, err := s.q.HeartRateCompact(ctx, db.HeartRateCompactParams{FromAt: tsAt(fromAt), ToAt: tsAt(toAt)})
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
