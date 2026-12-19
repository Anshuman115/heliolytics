package store

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/maxhr"
	"github.com/Anshuman115/heliolytics/internal/store/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

type DailyHRValue = health.DailyHR

func (s *Store) DailyRestingHr(ctx context.Context, from, to time.Time) ([]DailyHRValue, error) {
	rows, err := s.q.DailyRestingHr(ctx, db.DailyRestingHrParams{FromDay: pgDate(health.DayOf(from)), ToDay: pgDate(health.DayOf(to))})
	if err != nil {
		return nil, err
	}
	out := make([]DailyHRValue, 0, len(rows))
	for _, row := range rows {
		out = append(out, DailyHRValue{Day: dateOf(row.DayKey), BPM: float64(row.Bpm)})
	}
	return out, nil
}

func (t *Tx) DailyRestingHr(ctx context.Context, from, to time.Time) ([]DailyHRValue, error) {
	rows, err := t.q.DailyRestingHr(ctx, db.DailyRestingHrParams{FromDay: pgDate(health.DayOf(from)), ToDay: pgDate(health.DayOf(to))})
	if err != nil {
		return nil, err
	}
	out := make([]DailyHRValue, 0, len(rows))
	for _, row := range rows {
		out = append(out, DailyHRValue{Day: dateOf(row.DayKey), BPM: float64(row.Bpm)})
	}
	return out, nil
}

func (s *Store) ServedRestingHR(ctx context.Context, from, to time.Time) ([]DailyHRValue, error) {
	rows, err := s.q.ListServedRestingHr(ctx, db.ListServedRestingHrParams{
		FromDay: pgDate(health.DayOf(from)), ToDay: pgDate(health.DayOf(to)),
	})
	if err != nil {
		return nil, err
	}
	out := make([]DailyHRValue, 0, len(rows))
	for _, row := range rows {
		out = append(out, DailyHRValue{Day: dateOf(row.DayKey), BPM: float64(row.RestingHr.Float32)})
	}
	return out, nil
}

func (s *Store) DailyMaxHr(ctx context.Context, from, to time.Time) ([]DailyHRValue, error) {
	rows, err := s.q.DailyMaxHr(ctx, db.DailyMaxHrParams{FromDay: pgDate(health.DayOf(from)), ToDay: pgDate(health.DayOf(to))})
	if err != nil {
		return nil, err
	}
	out := make([]DailyHRValue, 0, len(rows))
	for _, row := range rows {
		out = append(out, DailyHRValue{Day: dateOf(row.DayKey), BPM: float64(row.Bpm)})
	}
	return out, nil
}

// MaxHRObservations loads the strap readings the maximum heart rate is learned from.
func (s *Store) MaxHRObservations(ctx context.Context, from, to time.Time) (maxhr.Observations, error) {
	var obs maxhr.Observations
	minutes, err := s.q.ListHeartRateMinuteSeries(ctx, db.ListHeartRateMinuteSeriesParams{FromAt: tsAt(from), ToAt: tsAt(to)})
	if err != nil {
		return obs, err
	}
	obs.Minutes = make([]maxhr.Minute, len(minutes))
	for i, m := range minutes {
		obs.Minutes[i] = maxhr.Minute{At: m.SampledAt.Time, BPM: int(m.Bpm)}
	}
	daily, err := s.DailyMaxHr(ctx, from, to)
	if err != nil {
		return obs, err
	}
	obs.DailyMax = make([]maxhr.DailyMax, len(daily))
	for i, d := range daily {
		obs.DailyMax[i] = maxhr.DailyMax{Day: d.Day, BPM: int(d.BPM)}
	}
	pai, err := s.q.LatestPaiMaxHr(ctx)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return obs, err
	default:
		obs.StrapMaxBPM = new(int(pai))
	}
	return obs, nil
}

func writeDailyHR(ctx context.Context, q *db.Queries, o health.Observations, sessionID string, observedAt time.Time, b *mutationBuilder) error {
	for i, rows := range [2][]health.DailyHRSample{o.DailyRestingHR, o.DailyMaxHR} {
		for chunk := range slices.Chunk(rows, sampleBatchSize) {
			n := len(chunk)
			p := db.UpsertDailyRestingHrParams{
				SessionID: sessionID, ObservedAt: tsAt(observedAt),
				SampledAt: make([]pgtype.Timestamptz, n), TzQuarterHours: make([]int16, n),
				Bpm: make([]int16, n), OutOfRange: make([]bool, n),
			}
			for j, row := range chunk {
				p.SampledAt[j], p.TzQuarterHours[j], p.Bpm[j], p.OutOfRange[j] = tsAt(row.At), row.TZQuarterHours, row.BPM, row.OutOfRange
			}
			var days []pgtype.Date
			var err error
			if i == 0 {
				days, err = q.UpsertDailyRestingHr(ctx, p)
			} else {
				days, err = q.UpsertDailyMaxHr(ctx, db.UpsertDailyMaxHrParams(p))
			}
			if err != nil {
				return err
			}
			for _, day := range days {
				b.addDay(dateOf(day))
			}
		}
	}
	return nil
}
