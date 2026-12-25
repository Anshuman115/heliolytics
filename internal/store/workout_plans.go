package store

import (
	"context"
	"time"

	"github.com/Anshuman115/heliolytics/internal/store/db"
)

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

// PutWorkoutPlanRow copies one stored plan unchanged, including its id and
// creation instant.
func (t *Tx) PutWorkoutPlanRow(ctx context.Context, plan WorkoutPlan) error {
	return t.q.InsertWorkoutPlan(ctx, insertWorkoutPlanParams(plan))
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
