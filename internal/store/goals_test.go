package store

import (
	"context"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/jackc/pgx/v5"
)

func seedDaily(t *testing.T, st *Store, statement string) {
	t.Helper()
	conn, err := pgx.Connect(context.Background(), st.pool.Config().ConnString())
	if err != nil {
		t.Fatalf("seed connect: %v", err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	if _, err := conn.Exec(context.Background(), statement); err != nil {
		t.Fatalf("seed: %v", err)
	}
}

func saveGoals(t *testing.T, st *Store, goals health.Goals[int32]) {
	t.Helper()
	mustTx(t, st, func(tx *Tx) error {
		return tx.PutGoals(context.Background(), goals)
	})
}

func TestGoalsEmptySingletonReadsNil(t *testing.T) {
	st := newTestStore(t)
	got, err := st.GetGoals(context.Background())
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got != nil {
		t.Fatalf("empty goals = %+v, want nil", got)
	}
}

func TestGoalsFullReplacementAndRead(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()

	saveGoals(t, st, health.Goals[int32]{Steps: 8000, SleepMin: 480, ActiveHours: 8, WorkoutsPerWeek: 4, ActiveKcal: 500})
	saveGoals(t, st, health.Goals[int32]{Steps: 1000, SleepMin: 300, ActiveHours: 1, WorkoutsPerWeek: 1, ActiveKcal: 100})

	got, err := st.GetGoals(ctx)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	want := health.Goals[int32]{Steps: 1000, SleepMin: 300, ActiveHours: 1, WorkoutsPerWeek: 1, ActiveKcal: 100}
	if got == nil || *got != want {
		t.Fatalf("goals = %+v, want %+v", got, want)
	}
}

func TestGoalsRejectOffStepAndOutOfRange(t *testing.T) {
	st := newTestStore(t)
	cases := []health.Goals[int32]{
		{Steps: 10250, SleepMin: 480, ActiveHours: 8, WorkoutsPerWeek: 4, ActiveKcal: 500},
		{Steps: 999, SleepMin: 480, ActiveHours: 8, WorkoutsPerWeek: 4, ActiveKcal: 500},
		{Steps: 8000, SleepMin: 485, ActiveHours: 8, WorkoutsPerWeek: 4, ActiveKcal: 500},
		{Steps: 8000, SleepMin: 480, ActiveHours: 0, WorkoutsPerWeek: 4, ActiveKcal: 500},
		{Steps: 8000, SleepMin: 480, ActiveHours: 8, WorkoutsPerWeek: 15, ActiveKcal: 500},
		{Steps: 8000, SleepMin: 480, ActiveHours: 8, WorkoutsPerWeek: 4, ActiveKcal: 125},
	}
	for _, goals := range cases {
		if err := st.WithTx(context.Background(), func(tx *Tx) error {
			return tx.PutGoals(context.Background(), goals)
		}); err == nil {
			t.Fatalf("stored invalid goals %+v", goals)
		}
		if got, err := st.GetGoals(context.Background()); err != nil || got != nil {
			t.Fatalf("invalid write left goals %+v (err %v)", got, err)
		}
	}
}

func TestGoalSuggestionsUseCompletedDays(t *testing.T) {
	st := newTestStore(t)
	now := health.Day(2026, time.December, 13).Add(10 * time.Hour)
	seedDaily(t, st, `INSERT INTO daily_metrics (day_key, steps, sleep_mins, workout_count) VALUES
		('2026-11-12', 20000, 600, 2),
		('2026-11-14', 10000, 480, 1),
		('2026-11-15', 6000, 420, 1),
		('2026-11-20', 0, NULL, 0),
		('2026-12-12', 8000, 450, 0),
		('2026-12-13', 40000, 600, 3)`)

	got, err := st.GoalSuggestions(context.Background(), now)
	if err != nil {
		t.Fatalf("suggest: %v", err)
	}
	if got == nil {
		t.Fatal("no suggestions")
	}
	// Steps: 10000, 6000, 0, 8000 over four days = 6000. The 11-12 value is
	// outside the 30-day window and today is excluded.
	if got.Steps == nil || *got.Steps != 6000 {
		t.Fatalf("steps = %v, want 6000", got.Steps)
	}
	// Sleep: 480, 420, 450 = 450.
	if got.SleepMin == nil || *got.SleepMin != 450 {
		t.Fatalf("sleepMin = %v, want 450", got.SleepMin)
	}
	// Workouts: 2 recorded * 7/30 = 0.47, below the minimum.
	if got.WorkoutsPerWeek != nil {
		t.Fatalf("workoutsPerWeek = %v, want null", got.WorkoutsPerWeek)
	}
	if got.ActiveHours != nil || got.ActiveKcal != nil {
		t.Fatalf("unstored metrics produced a suggestion: %+v", got)
	}

	// A saved target never feeds or overrides the suggestion or vice versa.
	saveGoals(t, st, health.Goals[int32]{Steps: 12000, SleepMin: 510, ActiveHours: 10, WorkoutsPerWeek: 5, ActiveKcal: 700})
	again, err := st.GoalSuggestions(context.Background(), now)
	if err != nil {
		t.Fatalf("suggest again: %v", err)
	}
	if again == nil || again.Steps == nil || *again.Steps != 6000 {
		t.Fatalf("saved target changed the steps suggestion: %+v", again)
	}
	saved, err := st.GetGoals(context.Background())
	if err != nil || saved == nil || saved.Steps != 12000 {
		t.Fatalf("suggestion overwrote the saved goal: %+v (err %v)", saved, err)
	}
}

func TestGoalSuggestionsRoundToNearestStep(t *testing.T) {
	st := newTestStore(t)
	now := health.Day(2026, time.December, 13).Add(10 * time.Hour)
	// One day of 7250 steps: 7250 is exactly a tie between 7000 and 7500.
	seedDaily(t, st, `INSERT INTO daily_metrics (day_key, steps, sleep_mins) VALUES ('2026-12-12', 7250, 487)`)

	got, err := st.GoalSuggestions(context.Background(), now)
	if err != nil {
		t.Fatalf("suggest: %v", err)
	}
	if got == nil || got.Steps == nil || *got.Steps != 7500 {
		t.Fatalf("steps = %+v, want a tie rounded up to 7500", got)
	}
	if got.SleepMin == nil || *got.SleepMin != 480 {
		t.Fatalf("sleepMin = %v, want 480 (487 rounds to 480)", got.SleepMin)
	}
}

func TestGoalSuggestionsNullOutsideLimits(t *testing.T) {
	st := newTestStore(t)
	now := health.Day(2026, time.December, 13).Add(10 * time.Hour)
	seedDaily(t, st, `INSERT INTO daily_metrics (day_key, steps) VALUES ('2026-12-12', 900)`)

	got, err := st.GoalSuggestions(context.Background(), now)
	if err != nil {
		t.Fatalf("suggest: %v", err)
	}
	if got != nil {
		t.Fatalf("suggestion = %+v, want nil when every mean is out of bounds", got)
	}
}
