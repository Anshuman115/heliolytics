package store

import (
	"context"
	"errors"
	"time"

	"github.com/Anshuman115/heliolytics/internal/store/db"
	"github.com/jackc/pgx/v5"
)

// JournalDay is what the owner noted for one day. A day without tags and text
// is not stored.
type JournalDay struct {
	Day  time.Time
	Tags []string
	Text string
}

func (s *Store) ListJournal(ctx context.Context, from, to time.Time) ([]JournalDay, error) {
	return listJournal(ctx, s.q, from, to)
}

func (t *Tx) ListJournal(ctx context.Context, from, to time.Time) ([]JournalDay, error) {
	return listJournal(ctx, t.q, from, to)
}

func listJournal(ctx context.Context, q *db.Queries, from, to time.Time) ([]JournalDay, error) {
	rows, err := q.ListJournalDays(ctx, db.ListJournalDaysParams{FromDay: pgDate(from), ToDay: pgDate(to)})
	if err != nil {
		return nil, err
	}
	out := make([]JournalDay, len(rows))
	for i, row := range rows {
		out[i] = JournalDay{Day: dateOf(row.DayKey), Tags: row.Tags, Text: row.Text}
	}
	return out, nil
}

// PutJournal stores the day, or removes it when tags and text are empty.
func (s *Store) PutJournal(ctx context.Context, day time.Time, tags []string, text string) error {
	return putJournal(ctx, s.q, day, tags, text)
}

func (t *Tx) PutJournal(ctx context.Context, day time.Time, tags []string, text string) error {
	return putJournal(ctx, t.q, day, tags, text)
}

func putJournal(ctx context.Context, q *db.Queries, day time.Time, tags []string, text string) error {
	if len(tags) == 0 && text == "" {
		return q.DeleteJournalDay(ctx, pgDate(day))
	}
	return q.UpsertJournalDay(ctx, db.UpsertJournalDayParams{Day: pgDate(day), Tags: tags, Text: text})
}

// FirstJournalDay returns nil when nothing was noted yet.
func (s *Store) FirstJournalDay(ctx context.Context) (*time.Time, error) {
	day, err := s.q.FirstJournalDay(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return dateVal(day), nil
}

// OwnJournalTags lists the tags outside fixed, most used first.
func (s *Store) OwnJournalTags(ctx context.Context, fixed []string, most int) ([]string, error) {
	return s.q.ListOwnJournalTags(ctx, db.ListOwnJournalTagsParams{Fixed: fixed, Most: int32(most)})
}
