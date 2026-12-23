package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func writeStepsTx(t *testing.T, st *Store, rows []health.StepSample, sessionID string, observedAt time.Time) (Mutation, error) {
	t.Helper()
	var out Mutation
	err := st.WithTx(context.Background(), func(tx *Tx) error {
		var err error
		out, err = tx.writeSteps(context.Background(), rows, sessionID, observedAt)
		return err
	})
	return out, err
}

func TestListActivitiesCountsStepsFromMinutesWhenTheStrapSentNoTotal(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	start := time.Date(2026, 10, 1, 3, 0, 0, 0, time.UTC)
	observedAt := start.Add(12 * time.Hour)
	seedSession(t, st, "workout-steps", start.Add(-time.Hour), observedAt)

	counted := workoutCandidate(start, start.Add(time.Hour))
	counted.Steps = nil
	sent := workoutCandidate(start.Add(2*time.Hour), start.Add(3*time.Hour))
	sent.Steps = new(900)
	unknown := workoutCandidate(start.Add(4*time.Hour), start.Add(5*time.Hour))
	unknown.Steps = nil
	mustTx(t, st, func(tx *Tx) error {
		_, err := tx.writeWorkouts(ctx, []health.ActivityRow{counted, sent, unknown}, "workout-steps", observedAt, false)
		return err
	})
	if _, err := writeStepsTx(t, st, []health.StepSample{
		{At: start.Add(-time.Minute), Steps: 50},
		{At: start, Steps: 70},
		{At: start.Add(59 * time.Minute), Steps: 30},
		{At: start.Add(time.Hour), Steps: 50},
		{At: start.Add(2 * time.Hour), Steps: 10},
	}, "workout-steps", observedAt); err != nil {
		t.Fatalf("write steps: %v", err)
	}

	got, err := st.ListActivities(ctx, "2026-10-01", "2026-10-01")
	if err != nil {
		t.Fatalf("list activities: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("activities = %+v", got)
	}
	if got[0].Row.Steps == nil || *got[0].Row.Steps != 100 {
		t.Fatalf("counted steps = %v, want 100 from the minutes inside", got[0].Row.Steps)
	}
	if got[1].Row.Steps == nil || *got[1].Row.Steps != 900 {
		t.Fatalf("sent steps = %v, want the strap's own 900", got[1].Row.Steps)
	}
	if got[2].Row.Steps != nil {
		t.Fatalf("steps without a minute = %d, want null", *got[2].Row.Steps)
	}
}

func TestStepSamplesPreserveObservedZero(t *testing.T) {
	st := newTestStore(t)
	at := time.Date(2026, 10, 1, 4, 0, 0, 0, time.UTC)
	seedSession(t, st, "step-zero", at.Add(-time.Hour), at)

	mut, err := writeStepsTx(t, st, []health.StepSample{{At: at, Steps: 0}}, "step-zero", at)
	if err != nil {
		t.Fatalf("write: %v", err)
	}
	if !mut.Changed || len(mut.Days) != 1 || !mut.Days[0].Equal(health.Day(2026, time.October, 1)) {
		t.Fatalf("mutation = %+v", mut)
	}
	if len(mut.Intervals) != 1 || !mut.Intervals[0].To.Equal(at.Add(time.Microsecond)) {
		t.Fatalf("intervals = %+v", mut.Intervals)
	}

	steps, err := listSteps(context.Background(), st.q, at.Add(-time.Hour), at.Add(time.Hour))
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if len(steps) != 1 || steps[0].Steps != 0 {
		t.Fatalf("stored steps = %+v, want one observed zero", steps)
	}
}

func TestStepSamplesRejectConflictingDuplicate(t *testing.T) {
	st := newTestStore(t)
	at := time.Date(2026, 10, 1, 4, 0, 0, 0, time.UTC)
	seedSession(t, st, "step-conflict", at.Add(-time.Hour), at)

	_, err := writeStepsTx(t, st, []health.StepSample{
		{At: at, Steps: 10},
		{At: at, Steps: 20},
	}, "step-conflict", at)
	var invalid *InvalidRowError
	if !errors.As(err, &invalid) {
		t.Fatalf("err = %v, want an invalid row error", err)
	}
	if n := countRows(t, st, "step_samples"); n != 0 {
		t.Fatalf("rows after a rejected batch = %d, want 0", n)
	}
}

func TestStepSamplesCollapseIdenticalDuplicates(t *testing.T) {
	st := newTestStore(t)
	at := time.Date(2026, 10, 1, 4, 0, 0, 0, time.UTC)
	seedSession(t, st, "step-dupe", at.Add(-time.Hour), at)

	if _, err := writeStepsTx(t, st, []health.StepSample{
		{At: at, Steps: 7},
		{At: at, Steps: 7},
	}, "step-dupe", at); err != nil {
		t.Fatalf("write: %v", err)
	}
	if n := countRows(t, st, "step_samples"); n != 1 {
		t.Fatalf("rows = %d, want 1", n)
	}
}

func TestStepSamplesOlderObservationCannotRegressValue(t *testing.T) {
	st := newTestStore(t)
	at := time.Date(2026, 10, 1, 4, 0, 0, 0, time.UTC)
	newer := at.Add(14 * 24 * time.Hour)
	older := at.Add(3 * 24 * time.Hour)
	seedSession(t, st, "step-newer", newer.Add(-time.Hour), newer)
	seedSession(t, st, "step-older", older.Add(-time.Hour), older)

	if _, err := writeStepsTx(t, st, []health.StepSample{{At: at, Steps: 60}}, "step-newer", newer); err != nil {
		t.Fatalf("newer write: %v", err)
	}
	mut, err := writeStepsTx(t, st, []health.StepSample{{At: at, Steps: 90}}, "step-older", older)
	if err != nil {
		t.Fatalf("older write: %v", err)
	}
	if mut.Changed || len(mut.Days) != 0 || len(mut.Intervals) != 0 {
		t.Fatalf("older observation reported a mutation: %+v", mut)
	}
	if got := storedStep(t, st, at); got != 60 {
		t.Fatalf("canonical steps = %d, want 60", got)
	}
}

func TestStepSamplesEqualValueFreshnessIsNotDirty(t *testing.T) {
	st := newTestStore(t)
	at := time.Date(2026, 10, 1, 4, 0, 0, 0, time.UTC)
	older := at.Add(3 * 24 * time.Hour)
	newer := at.Add(14 * 24 * time.Hour)
	seedSession(t, st, "step-fresh-a", older.Add(-time.Hour), older)
	seedSession(t, st, "step-fresh-b", newer.Add(-time.Hour), newer)

	if _, err := writeStepsTx(t, st, []health.StepSample{{At: at, Steps: 60}}, "step-fresh-a", older); err != nil {
		t.Fatalf("first write: %v", err)
	}
	mut, err := writeStepsTx(t, st, []health.StepSample{{At: at, Steps: 60}}, "step-fresh-b", newer)
	if err != nil {
		t.Fatalf("equal-value write: %v", err)
	}
	if mut.Changed {
		t.Fatalf("equal value advanced a dirty day: %+v", mut)
	}
	if got := scalarString(t, st,
		`SELECT session_id FROM step_samples WHERE sampled_at = $1`, at); got != "step-fresh-b" {
		t.Fatalf("lineage session = %s, want the newest observation", got)
	}
}

func TestStepSamplesExactRetryIsIdempotent(t *testing.T) {
	st := newTestStore(t)
	at := time.Date(2026, 10, 1, 4, 0, 0, 0, time.UTC)
	seedSession(t, st, "step-retry", at.Add(-time.Hour), at)

	if _, err := writeStepsTx(t, st, []health.StepSample{{At: at, Steps: 12}}, "step-retry", at); err != nil {
		t.Fatalf("write: %v", err)
	}
	mut, err := writeStepsTx(t, st, []health.StepSample{{At: at, Steps: 12}}, "step-retry", at)
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	if mut.Changed {
		t.Fatalf("retry reported a change: %+v", mut)
	}
	if n := countRows(t, st, "step_samples"); n != 1 {
		t.Fatalf("rows = %d, want 1", n)
	}
}

func TestStepSamplesRejectOutOfRangeValues(t *testing.T) {
	st := newTestStore(t)
	at := time.Date(2026, 10, 1, 4, 0, 0, 0, time.UTC)
	seedSession(t, st, "step-range", at.Add(-time.Hour), at)

	for _, value := range []int{-1, 401} {
		var invalid *InvalidRowError
		_, err := writeStepsTx(t, st, []health.StepSample{{At: at, Steps: value}}, "step-range", at)
		if !errors.As(err, &invalid) {
			t.Fatalf("steps=%d err = %v, want an invalid row error", value, err)
		}
	}
}

func storedStep(t *testing.T, st *Store, at time.Time) int {
	t.Helper()
	var steps int
	if err := st.pool.QueryRow(context.Background(),
		`SELECT steps FROM step_samples WHERE sampled_at = $1`, at).Scan(&steps); err != nil {
		t.Fatalf("read steps: %v", err)
	}
	return steps
}
