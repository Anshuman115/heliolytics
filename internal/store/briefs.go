package store

import (
	"context"
	"errors"
	"time"

	"github.com/Anshuman115/heliolytics/internal/store/db"
	"github.com/jackc/pgx/v5"
)

// Brief is the last text written for one day or week. Text is nil when the
// model's text was refused. WrittenAt is the time of the last attempt, and
// Attempts counts the attempts of that day.
type Brief struct {
	Kind      string
	Day       time.Time
	Text      *string
	InputHash []byte
	Attempts  int
	Model     string
	WrittenAt time.Time
}

// BriefsWanted reports whether AI and its briefs are both switched on.
func (s *Store) BriefsWanted(ctx context.Context) (bool, error) {
	return s.q.BriefsWanted(ctx)
}

// GetBrief returns nil when none was tried yet.
func (s *Store) GetBrief(ctx context.Context, kind string, day time.Time) (*Brief, error) {
	row, err := s.q.SelectBrief(ctx, db.SelectBriefParams{Kind: kind, Day: pgDate(day)})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &Brief{
		Kind:      kind,
		Day:       day,
		Text:      textVal(row.Text),
		InputHash: row.InputHash,
		Attempts:  int(row.Attempts),
		Model:     row.Model.String,
		WrittenAt: row.CreatedAt.Time,
	}, nil
}

func (s *Store) PutBrief(ctx context.Context, brief Brief) error {
	return s.q.UpsertBrief(ctx, db.UpsertBriefParams{
		Kind:      brief.Kind,
		Day:       pgDate(brief.Day),
		Text:      textPtr(brief.Text),
		InputHash: brief.InputHash,
		Attempts:  int32(brief.Attempts),
		Model:     brief.Model,
		CreatedAt: tsAt(brief.WrittenAt),
	})
}
