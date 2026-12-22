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

type Note struct {
	Day  time.Time
	Slot string
	Text string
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

func (s *Store) GetNotes(ctx context.Context, day time.Time) (map[string]string, error) {
	return getNotes(ctx, s.q, day)
}

func (t *Tx) GetNotes(ctx context.Context, day time.Time) (map[string]string, error) {
	return getNotes(ctx, t.q, day)
}

func getNotes(ctx context.Context, q *db.Queries, day time.Time) (map[string]string, error) {
	rows, err := q.ListNotes(ctx, pgDate(day))
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(rows))
	for _, row := range rows {
		out[row.Slot] = row.Text
	}
	return out, nil
}

func (s *Store) ListNotes(ctx context.Context) ([]Note, error) {
	return listNotes(ctx, s.q)
}

func (t *Tx) ListNotes(ctx context.Context) ([]Note, error) {
	return listNotes(ctx, t.q)
}

func listNotes(ctx context.Context, q *db.Queries) ([]Note, error) {
	rows, err := q.ListAllNotes(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Note, 0, len(rows))
	for _, row := range rows {
		out = append(out, Note{Day: dateOf(row.DayKey), Slot: row.Slot, Text: row.Text})
	}
	return out, nil
}

func (s *Store) PutNote(ctx context.Context, day time.Time, slot, text string) error {
	return putNote(ctx, s.q, day, slot, text)
}

func (t *Tx) PutNote(ctx context.Context, day time.Time, slot, text string) error {
	return putNote(ctx, t.q, day, slot, text)
}

func putNote(ctx context.Context, q *db.Queries, day time.Time, slot, text string) error {
	return q.UpsertNote(ctx, db.UpsertNoteParams{
		Day:  pgDate(day),
		Slot: slot,
		Text: text,
	})
}
