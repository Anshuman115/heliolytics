package store

import (
	"context"

	"github.com/Anshuman115/heliolytics/internal/store/db"
)

type SdnnDay struct {
	DayKey string
	MeanMs float64
	LastMs float64
}

func (s *Store) ListSdnnDays(ctx context.Context, from, to string) ([]SdnnDay, error) {
	fromDay, toDay, err := dayBounds(from, to)
	if err != nil {
		return nil, err
	}
	rows, err := s.q.ListSdnnDays(ctx, db.ListSdnnDaysParams{
		FromDay: pgDate(fromDay),
		ToDay:   pgDate(toDay),
	})
	if err != nil {
		return nil, err
	}
	out := make([]SdnnDay, 0, len(rows))
	for _, r := range rows {
		out = append(out, SdnnDay{
			DayKey: dayKeyOf(r.DayKey),
			MeanMs: r.MeanCentiMs / 100,
			LastMs: r.LastCentiMs / 100,
		})
	}
	return out, nil
}
