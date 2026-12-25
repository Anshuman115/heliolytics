package store

import (
	"context"
	"errors"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store/db"
	"github.com/jackc/pgx/v5"
)

type CheckIn struct {
	Day        time.Time
	Score      int
	AnsweredAt time.Time
}

func (s *Store) GetCheckIn(ctx context.Context, day time.Time) (*CheckIn, error) {
	return getCheckIn(ctx, s.q, day)
}

func (t *Tx) GetCheckIn(ctx context.Context, day time.Time) (*CheckIn, error) {
	return getCheckIn(ctx, t.q, day)
}

func getCheckIn(ctx context.Context, q *db.Queries, day time.Time) (*CheckIn, error) {
	row, err := q.SelectCheckIn(ctx, pgDate(day))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &CheckIn{
		Day:        health.DayOf(day),
		Score:      int(row.Score),
		AnsweredAt: row.AnsweredAt.Time,
	}, nil
}

func (s *Store) PutCheckIn(ctx context.Context, day time.Time, score int, answeredAt time.Time) error {
	return putCheckIn(ctx, s.q, day, score, answeredAt)
}

func (t *Tx) PutCheckIn(ctx context.Context, day time.Time, score int, answeredAt time.Time) error {
	return putCheckIn(ctx, t.q, day, score, answeredAt)
}

func putCheckIn(ctx context.Context, q *db.Queries, day time.Time, score int, answeredAt time.Time) error {
	if score < 1 || score > 5 {
		return invalidRow("check_ins", "score out of range")
	}
	return q.UpsertCheckIn(ctx, db.UpsertCheckInParams{
		Day:        pgDate(day),
		Score:      int16(score),
		AnsweredAt: tsAt(answeredAt),
	})
}

func (s *Store) ListCheckIns(ctx context.Context) ([]CheckIn, error) {
	return listCheckIns(ctx, s.q)
}

func (t *Tx) ListCheckIns(ctx context.Context) ([]CheckIn, error) {
	return listCheckIns(ctx, t.q)
}

func listCheckIns(ctx context.Context, q *db.Queries) ([]CheckIn, error) {
	rows, err := q.ListCheckIns(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]CheckIn, 0, len(rows))
	for _, row := range rows {
		out = append(out, CheckIn{
			Day:        dateOf(row.DayKey),
			Score:      int(row.Score),
			AnsweredAt: row.AnsweredAt.Time,
		})
	}
	return out, nil
}
