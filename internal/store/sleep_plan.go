package store

import (
	"context"
	"errors"
	"time"

	"github.com/Anshuman115/heliolytics/internal/store/db"
	"github.com/jackc/pgx/v5"
)

type SleepPlan struct {
	WakeWeekday     string
	WakeWeekend     string
	DaysMask        string
	WindDownLeadMin *int
	UpdatedAt       time.Time
}

func (s *Store) GetSleepPlan(ctx context.Context) (*SleepPlan, error) {
	return getSleepPlan(ctx, s.q)
}

func (t *Tx) GetSleepPlan(ctx context.Context) (*SleepPlan, error) {
	return getSleepPlan(ctx, t.q)
}

func getSleepPlan(ctx context.Context, q *db.Queries) (*SleepPlan, error) {
	row, err := q.SelectSleepPlan(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &SleepPlan{
		WakeWeekday:     row.WakeWeekday,
		WakeWeekend:     row.WakeWeekend,
		DaysMask:        row.DaysMask,
		WindDownLeadMin: int4Val(row.WindDownLeadMin),
		UpdatedAt:       row.UpdatedAt.Time,
	}, nil
}

// PutSleepPlan stores the singleton plan. A nil WindDownLeadMin keeps the
// stored lead when a row already exists.
func (s *Store) PutSleepPlan(ctx context.Context, plan SleepPlan) error {
	return putSleepPlan(ctx, s.q, plan)
}

func (t *Tx) PutSleepPlan(ctx context.Context, plan SleepPlan) error {
	return putSleepPlan(ctx, t.q, plan)
}

func putSleepPlan(ctx context.Context, q *db.Queries, plan SleepPlan) error {
	return q.UpsertSleepPlan(ctx, db.UpsertSleepPlanParams{
		WakeWeekday:     plan.WakeWeekday,
		WakeWeekend:     plan.WakeWeekend,
		DaysMask:        plan.DaysMask,
		WindDownLeadMin: int4Ptr(plan.WindDownLeadMin),
		UpdatedAt:       tsAt(plan.UpdatedAt),
	})
}
