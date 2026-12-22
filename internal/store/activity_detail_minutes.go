package store

import (
	"context"
	"slices"
	"time"

	"github.com/Anshuman115/heliolytics/internal/floors"
	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/onfeet"
	"github.com/Anshuman115/heliolytics/internal/store/db"
	"github.com/jackc/pgx/v5/pgtype"
)

func writeActivityDetailMinutes(ctx context.Context, q *db.Queries, rows []health.ActivityDetailMinute, sessionID string, observedAt time.Time) error {
	for chunk := range slices.Chunk(rows, sampleBatchSize) {
		p := db.UpsertActivityDetailMinutesParams{
			SessionID:    sessionID,
			ObservedAt:   tsAt(observedAt),
			SampledAt:    make([]pgtype.Timestamptz, len(chunk)),
			Version:      make([]int16, len(chunk)),
			DistanceType: make([]int16, len(chunk)),
			Floors:       make([]int16, len(chunk)),
			Run:          make([]int16, len(chunk)),
			FatBurn:      make([]int16, len(chunk)),
			Stand:        make([]int16, len(chunk)),
			Walk:         make([]int16, len(chunk)),
			Sit:          make([]int16, len(chunk)),
			Steps:        make([]int16, len(chunk)),
			Calories:     make([]int16, len(chunk)),
			DistanceCm:   make([]int32, len(chunk)),
			OutOfRange:   make([]bool, len(chunk)),
		}
		for i := range chunk {
			r := chunk[i]
			p.SampledAt[i] = tsAt(r.At)
			p.Version[i] = int16(r.Version)
			p.DistanceType[i] = int16(r.DistanceType)
			p.Floors[i] = int16(r.Floors)
			p.Run[i] = int16(r.Run)
			p.FatBurn[i] = int16(r.FatBurn)
			p.Stand[i] = int16(r.Stand)
			p.Walk[i] = int16(r.Walk)
			p.Sit[i] = int16(r.Sit)
			p.Steps[i] = int16(r.Steps)
			p.Calories[i] = int16(r.Calories)
			p.DistanceCm[i] = int32(r.DistanceCm)
			p.OutOfRange[i] = r.OutOfRange
		}
		if err := q.UpsertActivityDetailMinutes(ctx, p); err != nil {
			return err
		}
	}
	return nil
}

// ListFloorMinutes returns the served floors minutes of one IST day, oldest
// first.
func (s *Store) ListFloorMinutes(ctx context.Context, day time.Time) ([]floors.Minute, error) {
	rows, err := s.q.ListActivityDetailMinutesByDay(ctx, pgDate(health.DayOf(day)))
	if err != nil {
		return nil, err
	}
	out := make([]floors.Minute, 0, len(rows))
	for _, r := range rows {
		out = append(out, floors.Minute{At: r.SampledAt.Time, Floors: int(r.Floors)})
	}
	return out, nil
}

// ListPostureMinutes returns the served 0x58 posture minutes of one IST day,
// oldest first.
func (s *Store) ListPostureMinutes(ctx context.Context, day time.Time) ([]onfeet.Minute, error) {
	rows, err := s.q.ListPostureMinutesByDay(ctx, pgDate(health.DayOf(day)))
	if err != nil {
		return nil, err
	}
	out := make([]onfeet.Minute, 0, len(rows))
	for _, r := range rows {
		out = append(out, onfeet.Minute{
			At:    r.SampledAt.Time,
			Run:   int(r.Run),
			Walk:  int(r.Walk),
			Stand: int(r.Stand),
			Sit:   int(r.Sit),
		})
	}
	return out, nil
}

// ListFloorDayTotals returns daily floors sums over the inclusive IST day range,
// oldest first, omitting days with no served minute.
func (s *Store) ListFloorDayTotals(ctx context.Context, from, to time.Time) ([]floors.DailyTotal, error) {
	rows, err := s.q.ListActivityDetailTotals(ctx, db.ListActivityDetailTotalsParams{
		FromDay: pgDate(health.DayOf(from)),
		ToDay:   pgDate(health.DayOf(to)),
	})
	if err != nil {
		return nil, err
	}
	out := make([]floors.DailyTotal, 0, len(rows))
	for _, r := range rows {
		out = append(out, floors.DailyTotal{DayKey: dayKeyOf(r.DayKey), Floors: int(r.Floors)})
	}
	return out, nil
}
