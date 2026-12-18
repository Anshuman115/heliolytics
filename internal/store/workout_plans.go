package store

import (
	"context"
	"errors"
	"time"

	"github.com/Anshuman115/heliolytics/internal/store/db"
	"github.com/jackc/pgx/v5"
)

const WorkoutPlanLimit = 10

var ErrWorkoutPlanLimit = errors.New("workout plan limit reached")

type WorkoutPlan struct {
	ID           string
	Name         string
	Reps         int
	RepDistanceM *int
	RepSec       *int
	RestSec      int
	SportID      string
	CreatedAt    time.Time
}

func (s *Store) ListWorkoutPlans(ctx context.Context) ([]WorkoutPlan, error) {
	return listWorkoutPlans(ctx, s.q)
}

func (t *Tx) ListWorkoutPlans(ctx context.Context) ([]WorkoutPlan, error) {
	return listWorkoutPlans(ctx, t.q)
}

func listWorkoutPlans(ctx context.Context, q *db.Queries) ([]WorkoutPlan, error) {
	rows, err := q.ListWorkoutPlans(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]WorkoutPlan, 0, len(rows))
	for _, row := range rows {
		out = append(out, WorkoutPlan{
			ID:           row.ID,
			Name:         row.Name,
			Reps:         int(row.Reps),
			RepDistanceM: int4Val(row.RepDistanceM),
			RepSec:       int4Val(row.RepSec),
			RestSec:      int(row.RestSec),
			SportID:      row.SportID,
			CreatedAt:    row.CreatedAt.Time,
		})
	}
	return out, nil
}

// CreateWorkoutPlan returns an existing equal plan, else stores plan when
// fewer than WorkoutPlanLimit plans exist. The table lock serializes writers.
func (s *Store) CreateWorkoutPlan(ctx context.Context, plan WorkoutPlan) (*WorkoutPlan, error) {
	var saved WorkoutPlan
	err := s.WithTx(ctx, func(tx *Tx) error {
		if _, err := tx.tx.Exec(ctx, "LOCK TABLE workout_plans IN SHARE ROW EXCLUSIVE MODE"); err != nil {
			return err
		}
		existing, err := selectWorkoutPlanByFields(ctx, tx.q, plan)
		if errors.Is(err, pgx.ErrNoRows) {
			existing, err = nil, nil
		}
		if err != nil {
			return err
		}
		if existing != nil {
			saved = *existing
			return nil
		}
		count, err := tx.q.CountWorkoutPlans(ctx)
		if err != nil {
			return err
		}
		if count >= WorkoutPlanLimit {
			return ErrWorkoutPlanLimit
		}
		if err := tx.q.InsertWorkoutPlan(ctx, insertWorkoutPlanParams(plan)); err != nil {
			return err
		}
		saved = plan
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &saved, nil
}

// PutWorkoutPlanRow copies one stored plan unchanged, including its id and
// creation instant, without dedupe or limit checks.
func (t *Tx) PutWorkoutPlanRow(ctx context.Context, plan WorkoutPlan) error {
	return t.q.InsertWorkoutPlan(ctx, insertWorkoutPlanParams(plan))
}

func selectWorkoutPlanByFields(ctx context.Context, q *db.Queries, plan WorkoutPlan) (*WorkoutPlan, error) {
	row, err := q.SelectWorkoutPlanByFields(ctx, db.SelectWorkoutPlanByFieldsParams{
		Name:         plan.Name,
		Reps:         int32(plan.Reps),
		RepDistanceM: int4Ptr(plan.RepDistanceM),
		RepSec:       int4Ptr(plan.RepSec),
		RestSec:      int32(plan.RestSec),
		SportID:      plan.SportID,
	})
	if err != nil {
		return nil, err
	}
	return &WorkoutPlan{
		ID:           row.ID,
		Name:         row.Name,
		Reps:         int(row.Reps),
		RepDistanceM: int4Val(row.RepDistanceM),
		RepSec:       int4Val(row.RepSec),
		RestSec:      int(row.RestSec),
		SportID:      row.SportID,
		CreatedAt:    row.CreatedAt.Time,
	}, nil
}

func insertWorkoutPlanParams(plan WorkoutPlan) db.InsertWorkoutPlanParams {
	return db.InsertWorkoutPlanParams{
		ID:           plan.ID,
		Name:         plan.Name,
		Reps:         int32(plan.Reps),
		RepDistanceM: int4Ptr(plan.RepDistanceM),
		RepSec:       int4Ptr(plan.RepSec),
		RestSec:      int32(plan.RestSec),
		SportID:      plan.SportID,
		CreatedAt:    tsAt(plan.CreatedAt),
	}
}
