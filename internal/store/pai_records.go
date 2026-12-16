package store

import (
	"context"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store/db"
)

// writePAIRecords stores each decoded record. A copy at a stored time adds its
// sources; the newer observation tuple replaces the fields, and a flagged copy
// never replaces an eligible one.
func writePAIRecords(ctx context.Context, q *db.Queries, rows []health.PAIRecord,
	sessionID string, observedAt time.Time) error {
	for _, r := range rows {
		at, err := sampleInstant(r.SampledAt, "pai_records")
		if err != nil {
			return err
		}
		if len(r.Sources) == 0 {
			return invalidRow("pai_records", "sources required")
		}
		params := db.UpsertPaiRecordParams{
			SampledAt:      tsAt(at),
			Version:        int16(r.Version),
			Timezone:       int64(r.Timezone),
			ActivityScores: r.Activity,
			ZonePai:        r.ZonePAI,
			ZoneMinutes:    widen[uint16, int32](r.ZoneMinutes),
			DailyPai:       r.DailyPAI,
			TotalPai:       r.TotalPAI,
			RestingHr:      int32(r.RestingHR),
			MaxHr:          int32(r.MaxHR),
			RecordIndex:    int16(r.Index),
			RecordType:     int16(r.Kind),
			NextDayScores:  r.NextDay,
			ZoneLimits:     widen[uint8, int16](r.ZoneLimits),
			Gender:         int2Ptr(r.Gender),
			Age:            int2Ptr(r.Age),
			Sources:        r.Sources,
			OutOfRange:     r.OutOfRange,
			SessionID:      sessionID,
			ObservedAt:     tsAt(observedAt),
		}
		if err := q.UpsertPaiRecord(ctx, params); err != nil {
			return err
		}
	}
	return nil
}

func widen[From, To ~int | ~uint8 | ~uint16 | ~int16 | ~int32](in []From) []To {
	if in == nil {
		return nil
	}
	out := make([]To, len(in))
	for i, v := range in {
		out[i] = To(v)
	}
	return out
}
