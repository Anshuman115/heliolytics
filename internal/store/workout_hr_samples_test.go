package store

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func TestWorkoutHRSamplesRoundTripPrecedenceAndLink(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	day := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	seedSession(t, st, "detail-a", day.Add(-time.Hour), day.Add(4*time.Hour))
	seedSession(t, st, "detail-b", day.Add(-time.Hour), day.Add(4*time.Hour))
	track := day.Add(time.Hour).Unix()
	other := track + 1

	rows := []health.WorkoutHRSample{
		{TrackID: track, At: day.Add(time.Hour), BPM: 60},
		{TrackID: track, At: day.Add(time.Hour + time.Second), BPM: 29, OutOfRange: true},
		{TrackID: other, At: day.Add(time.Hour), BPM: 62},
	}
	mustTx(t, st, func(tx *Tx) error {
		out, err := writeTable(ctx, tx, workoutHRTable, rows, "detail-a", day.Add(time.Hour))
		if err != nil {
			return err
		}
		if !out.Changed {
			t.Fatal("new workout HR samples reported no change")
		}
		workout := workoutCandidate(day.Add(time.Hour), day.Add(2*time.Hour))
		workout.TrackID = &track
		if _, err := tx.writeWorkouts(ctx, []health.ActivityRow{workout}, "detail-a", day.Add(time.Hour), false); err != nil {
			return err
		}
		return tx.linkWorkoutDetails(ctx, health.Observations{
			WorkoutHRSamples: rows,
			Workouts:         []health.ActivityRow{workout},
		})
	})
	want := fmt.Sprintf("%d:%d:60:false,%d:%d:62:false,%d:%d:29:true",
		track, day.Add(time.Hour).Unix(), other, day.Add(time.Hour).Unix(),
		track, day.Add(time.Hour+time.Second).Unix())
	got := scalarString(t, st, `SELECT string_agg(track_id || ':' || extract(epoch FROM sampled_at)::bigint ||
		':' || bpm || ':' || out_of_range, ',' ORDER BY sampled_at, track_id, flag_key)
		FROM workout_hr_samples`)
	if got != want {
		t.Fatalf("rows = %s, want %s", got, want)
	}
	if got := scalarInt(t, st, `SELECT count(*) FROM workout_hr_samples WHERE workout_started_at IS NOT NULL`); got != 2 {
		t.Fatalf("linked rows = %d, want the two samples for the canonical track", got)
	}
	if got := scalarBool(t, st, `SELECT has_detail FROM activities WHERE started_at = $1`, day.Add(time.Hour)); !got {
		t.Fatal("has_detail = false, want true after linking")
	}

	// A newer observation replaces the eligible value; an older one is ignored.
	mustTx(t, st, func(tx *Tx) error {
		_, err := writeTable(ctx, tx, workoutHRTable, []health.WorkoutHRSample{
			{TrackID: track, At: day.Add(time.Hour), BPM: 70},
		}, "detail-b", day.Add(3*time.Hour))
		return err
	})
	mustTx(t, st, func(tx *Tx) error {
		_, err := writeTable(ctx, tx, workoutHRTable, []health.WorkoutHRSample{
			{TrackID: track, At: day.Add(time.Hour), BPM: 80},
		}, "detail-a", day.Add(2*time.Hour))
		return err
	})
	if got := scalarInt(t, st, `SELECT bpm FROM workout_hr_samples WHERE track_id = $1 AND sampled_at = $2 AND NOT out_of_range`,
		track, day.Add(time.Hour)); got != 70 {
		t.Fatalf("eligible bpm = %d, want the newer 70", got)
	}
}

func TestWorkoutHRSamplesRejectUnflaggedOutOfRange(t *testing.T) {
	st := newTestStore(t)
	day := health.Day(2026, time.October, 1)
	seedSession(t, st, "detail-range", day.Add(-time.Hour), day.Add(time.Hour))
	for _, row := range []health.WorkoutHRSample{
		{TrackID: 1, At: day.Add(time.Hour), BPM: 29},
		{TrackID: 1, At: day.Add(time.Hour), BPM: 221},
		{TrackID: 1, At: day.Add(time.Hour), BPM: 256},
		{TrackID: -1, At: day.Add(time.Hour), BPM: 60},
		{TrackID: 4294967296, At: day.Add(time.Hour), BPM: 60},
	} {
		err := st.WithTx(context.Background(), func(tx *Tx) error {
			_, err := writeTable(context.Background(), tx, workoutHRTable,
				[]health.WorkoutHRSample{row}, "detail-range", day.Add(time.Hour))
			return err
		})
		var invalid *InvalidRowError
		if !errors.As(err, &invalid) {
			t.Fatalf("row %+v err = %v, want InvalidRowError", row, err)
		}
	}
	if n := countRows(t, st, "workout_hr_samples"); n != 0 {
		t.Fatalf("rows after rejected writes = %d, want 0", n)
	}
}
