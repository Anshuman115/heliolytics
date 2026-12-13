package store

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store/db"
	"github.com/jackc/pgx/v5"
)

func (s *Store) GetGoals(ctx context.Context) (*health.Goals[int32], error) {
	return getGoals(ctx, s.q)
}

func (t *Tx) GetGoals(ctx context.Context) (*health.Goals[int32], error) {
	return getGoals(ctx, t.q)
}

func getGoals(ctx context.Context, q *db.Queries) (*health.Goals[int32], error) {
	row, err := q.SelectGoals(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &health.Goals[int32]{
		Steps: row.Steps, SleepMin: row.SleepMin, ActiveHours: row.ActiveHours,
		WorkoutsPerWeek: row.WorkoutsPerWeek, ActiveKcal: row.ActiveKcal,
	}, nil
}

func (s *Store) PutGoals(ctx context.Context, goals health.Goals[int32]) error {
	return putGoals(ctx, s.q, goals)
}

func (t *Tx) PutGoals(ctx context.Context, goals health.Goals[int32]) error {
	return putGoals(ctx, t.q, goals)
}

func putGoals(ctx context.Context, q *db.Queries, goals health.Goals[int32]) error {
	return q.UpsertGoals(ctx, db.UpsertGoalsParams{
		Steps: goals.Steps, SleepMin: goals.SleepMin, ActiveHours: goals.ActiveHours,
		WorkoutsPerWeek: goals.WorkoutsPerWeek, ActiveKcal: goals.ActiveKcal,
	})
}

func (s *Store) GoalSuggestions(ctx context.Context, now time.Time) (*health.Goals[*int32], error) {
	const historyDays = 30
	today := health.DayOf(now)
	history, err := s.q.ReadGoalHistory(ctx, db.ReadGoalHistoryParams{
		FirstDay: pgDate(today.AddDate(0, 0, -historyDays)),
		Today:    pgDate(today),
	})
	if err != nil {
		return nil, err
	}
	limits := health.GoalLimits()
	suggested := health.Goals[*int32]{
		Steps:           suggestGoal(history.StepsSum, history.StepsDays, limits.Steps),
		SleepMin:        suggestGoal(history.SleepSum, history.SleepDays, limits.SleepMin),
		WorkoutsPerWeek: suggestGoal(history.Workouts*7, historyDays, limits.WorkoutsPerWeek),
	}
	if suggested == (health.Goals[*int32]{}) {
		return nil, nil
	}
	return &suggested, nil
}

func suggestGoal(sum, count int64, limit health.GoalLimit) *int32 {
	if count == 0 || sum < int64(limit.Min)*count || sum > int64(limit.Max)*count {
		return nil
	}
	mean := float64(sum) / float64(count)
	return new(limit.Min + limit.Step*int32(math.Round((mean-float64(limit.Min))/float64(limit.Step))))
}
