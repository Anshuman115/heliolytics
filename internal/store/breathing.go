package store

import (
	"context"
	"time"

	"github.com/Anshuman115/heliolytics/internal/store/db"
)

type BreathingNight struct {
	DayKey     string
	BelongTime time.Time
	EventCount int
}

func (s *Store) ListBreathingNights(ctx context.Context, from, to string) ([]BreathingNight, error) {
	fromDay, toDay, err := dayBounds(from, to)
	if err != nil {
		return nil, err
	}
	rows, err := s.q.ListSleepOxygenNightsByDay(ctx, db.ListSleepOxygenNightsByDayParams{
		FromDay: pgDate(fromDay),
		ToDay:   pgDate(toDay),
	})
	if err != nil {
		return nil, err
	}
	out := make([]BreathingNight, 0, len(rows))
	for _, r := range rows {
		out = append(out, BreathingNight{
			DayKey:     dayKeyOf(r.DayKey),
			BelongTime: r.BelongTime.Time,
			EventCount: int(r.EventCount),
		})
	}
	return out, nil
}
