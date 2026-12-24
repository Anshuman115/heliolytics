package store

import (
	"context"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store/db"
)

// StrapReadiness is the strap's own readiness score for one day. It is served
// beside our readiness and never feeds it.
type StrapReadiness struct {
	DayKey      string                   `json:"dayKey"`
	Score       int                      `json:"score"`
	SleepHrvMs  int                      `json:"sleepHrvMs"`
	SleepRhrBpm int                      `json:"sleepRhrBpm"`
	Components  StrapReadinessComponents `json:"components"`
}

type StrapReadinessComponents struct {
	Hrv       *int `json:"hrv"`
	SkinTemp  *int `json:"skinTemp"`
	RestingHr *int `json:"restingHr"`
	Breathing *int `json:"breathing"`
}

// writeStrapReadiness stores one row per IST day. The greater strap update
// time wins, then the newer observation tuple; a flagged copy never replaces
// an eligible one.
func writeStrapReadiness(ctx context.Context, q *db.Queries, rows []health.StrapReadiness,
	sessionID string, observedAt time.Time) error {
	for _, r := range rows {
		at, err := sampleInstant(r.ScoredAt, "strap_readiness")
		if err != nil {
			return err
		}
		if err := q.UpsertStrapReadiness(ctx, db.UpsertStrapReadinessParams{
			ScoredAt:       tsAt(at),
			StrapUpdatedAt: int64(r.StrapUpdatedAt),
			TzQuarterHours: int16(r.TZQuarterHours),
			Status:         int16(r.Status),
			SleepHrvMs:     int16(r.SleepHRVMs),
			SleepRhrBpm:    int16(r.SleepRHRBpm),
			InsightID:      int16(r.InsightID),
			AlgorithmMajor: int16(r.AlgorithmMajor),
			AlgorithmMinor: int16(r.AlgorithmMinor),
			Score:          int16(r.Score),
			Physical:       int2Ptr(r.Physical),
			Mental:         int2Ptr(r.Mental),
			HrvScore:       int2Ptr(r.HRVScore),
			SkinTempScore:  int2Ptr(r.SkinTempScore),
			RestingHrScore: int2Ptr(r.RestingHRScore),
			BreathingScore: int2Ptr(r.BreathingScore),
			Tail:           r.Tail[:],
			OutOfRange:     r.OutOfRange,
			SessionID:      sessionID,
			ObservedAt:     tsAt(observedAt),
		}); err != nil {
			return err
		}
	}
	return nil
}

// ListStrapReadiness returns the eligible strap scores of the days, by day key.
func (s *Store) ListStrapReadiness(ctx context.Context, from, to string) (map[string]StrapReadiness, error) {
	fromDay, toDay, err := dayBounds(from, to)
	if err != nil {
		return nil, err
	}
	rows, err := s.q.ListStrapReadiness(ctx, db.ListStrapReadinessParams{
		FromDay: pgDate(fromDay),
		ToDay:   pgDate(toDay),
	})
	if err != nil {
		return nil, err
	}
	out := make(map[string]StrapReadiness, len(rows))
	for _, r := range rows {
		day := dayKeyOf(r.DayKey)
		out[day] = StrapReadiness{
			DayKey:      day,
			Score:       int(r.Score),
			SleepHrvMs:  int(r.SleepHrvMs),
			SleepRhrBpm: int(r.SleepRhrBpm),
			Components: StrapReadinessComponents{
				Hrv:       int2Val(r.HrvScore),
				SkinTemp:  int2Val(r.SkinTempScore),
				RestingHr: int2Val(r.RestingHrScore),
				Breathing: int2Val(r.BreathingScore),
			},
		}
	}
	return out, nil
}
