package store

import (
	"context"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/readiness"
	"github.com/Anshuman115/heliolytics/internal/store/db"
)

// StrapReadiness is the strap's readiness for one day. Its score is the day's
// readiness, and HoldingBack names the parts below the fair band.
type StrapReadiness struct {
	DayKey      string                   `json:"dayKey"`
	Score       int                      `json:"score"`
	SleepHrvMs  int                      `json:"sleepHrvMs"`
	SleepRhrBpm int                      `json:"sleepRhrBpm"`
	Components  StrapReadinessComponents `json:"components"`
	HoldingBack []string                 `json:"holdingBack"`

	observedAt time.Time
}

type StrapReadinessComponents struct {
	Hrv       *int `json:"hrv"`
	SkinTemp  *int `json:"skinTemp"`
	RestingHr *int `json:"restingHr"`
	Breathing *int `json:"breathing"`
}

func (c StrapReadinessComponents) holdingBack() []string {
	out := []string{}
	for _, part := range []struct {
		name  string
		score *int
	}{
		{"hrv", c.Hrv}, {"skinTemp", c.SkinTemp}, {"restingHr", c.RestingHr}, {"breathing", c.Breathing},
	} {
		if part.score != nil && *part.score < readiness.FairFrom {
			out = append(out, part.name)
		}
	}
	return out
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

// strapReadinessByDay returns the eligible strap scores of the days, by day key.
func (s *Store) strapReadinessByDay(ctx context.Context, fromDay, toDay time.Time) (map[string]StrapReadiness, error) {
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
		components := StrapReadinessComponents{
			Hrv:       int2Val(r.HrvScore),
			SkinTemp:  int2Val(r.SkinTempScore),
			RestingHr: int2Val(r.RestingHrScore),
			Breathing: int2Val(r.BreathingScore),
		}
		out[day] = StrapReadiness{
			DayKey:      day,
			Score:       int(r.Score),
			SleepHrvMs:  int(r.SleepHrvMs),
			SleepRhrBpm: int(r.SleepRhrBpm),
			Components:  components,
			HoldingBack: components.holdingBack(),
			observedAt:  r.ObservedAt.Time,
		}
	}
	return out, nil
}
