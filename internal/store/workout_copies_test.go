package store

import (
	"context"
	"crypto/sha256"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/schema"
)

var copyStart = time.Date(2026, 12, 6, 4, 0, 0, 0, time.UTC)

func copyStore(t *testing.T) *Store {
	t.Helper()
	st := newTestStore(t)
	seedDaily(t, st, `INSERT INTO sync_sessions (session_id, device_mac, started_at, ended_at, catalog)
		VALUES ('copies', '02:00:00:00:00:01', '2026-12-01T00:00:00Z', '2026-12-20T00:00:00Z', '{}')`)
	return st
}

func seedStrapWorkout(t *testing.T, st *Store, kind string, start, end time.Time) string {
	t.Helper()
	if _, err := st.pool.Exec(context.Background(), `INSERT INTO activities
		(started_at, kind, ended_at, sport_type, sport_name, calories, avg_hr, max_hr, min_hr, steps,
		 aerobic_te, has_detail, observed_at, session_id, track_id)
		VALUES ($1, $2, $3, 1, 'Run', 300, 120, 150, 90, 4000, 3.2, true, $1, 'copies', $4)`,
		start, kind, end, start.Unix()); err != nil {
		t.Fatalf("seed strap workout: %v", err)
	}
	return activityIDOf(kind, start)
}

type phoneSeed struct {
	client     string
	state      string
	start, end time.Time
	steps      *int
	hr         []int
}

func savePhone(t *testing.T, st *Store, seed phoneSeed) string {
	t.Helper()
	if seed.state == "" {
		seed.state = "finished"
	}
	in := PhoneWorkoutWrite{
		ClientID: seed.client, SportID: "run", State: seed.state, StartedAt: seed.start,
		Steps: seed.steps, DistanceM: new(5000),
		RequestHash: sha256.Sum256([]byte(seed.client + seed.state)),
	}
	if seed.state == "finished" {
		in.EndedAt = &seed.end
	}
	for i, bpm := range seed.hr {
		in.Samples = append(in.Samples, PhoneWorkoutSample{
			Seq: i, TS: seed.start.Add(time.Duration(i+1) * time.Second), HR: new(bpm),
		})
	}
	var id string
	mustTx(t, st, func(tx *Tx) error {
		saved, err := tx.SavePhoneWorkout(context.Background(), in, seed.start)
		id = saved.Workout.ID
		return err
	})
	return id
}

func servedIn(t *testing.T, st *Store, from, to time.Time) []ServedActivity {
	t.Helper()
	served, err := st.ListServedActivities(context.Background(), from, to)
	if err != nil {
		t.Fatalf("ListServedActivities: %v", err)
	}
	return served
}

func servedDay(t *testing.T, st *Store) []ServedActivity {
	t.Helper()
	return servedIn(t, st, copyStart.Add(-time.Hour), copyStart.Add(3*time.Hour))
}

func wantServedIDs(t *testing.T, served []ServedActivity, ids ...string) {
	t.Helper()
	got := make([]string, len(served))
	for i, activity := range served {
		got[i] = activity.ID
	}
	if len(got) != len(ids) {
		t.Fatalf("served = %v, want %v", got, ids)
	}
	for i := range ids {
		if got[i] != ids[i] {
			t.Fatalf("served = %v, want %v", got, ids)
		}
	}
}

func TestPhoneWorkoutTakesStrapCopyFigures(t *testing.T) {
	st := copyStore(t)
	seedStrapWorkout(t, st, health.KindWorkout, copyStart, copyStart.Add(time.Hour))
	phoneStart, phoneEnd := copyStart.Add(800*time.Millisecond), copyStart.Add(time.Hour)
	id := savePhone(t, st, phoneSeed{client: "a", start: phoneStart, end: phoneEnd})

	served := servedDay(t, st)
	wantServedIDs(t, served, id)
	got := served[0]
	if got.Origin != ActivityOriginPhone || *got.SportID != "run" || *got.DistanceM != 5000 ||
		!got.Row.StartedAt.Equal(phoneStart) || !got.Row.EndedAt.Equal(phoneEnd) {
		t.Fatalf("phone fields = %+v", got)
	}
	row := got.Row
	if row.AerobicTE == nil || *row.AerobicTE != float64(float32(3.2)) || row.Steps == nil || *row.Steps != 4000 ||
		row.AvgHR == nil || *row.AvgHR != 120 || *row.MaxHR != 150 || *row.MinHR != 90 {
		t.Fatalf("strap figures = %+v", row)
	}
}

func TestPhoneWorkoutKeepsItsOwnStepsAndHeartRate(t *testing.T) {
	st := copyStore(t)
	seedStrapWorkout(t, st, health.KindWorkout, copyStart, copyStart.Add(time.Hour))
	id := savePhone(t, st, phoneSeed{client: "a", start: copyStart, end: copyStart.Add(time.Hour),
		steps: new(100), hr: []int{100, 110}})

	served := servedDay(t, st)
	wantServedIDs(t, served, id)
	row := served[0].Row
	if *row.Steps != 100 || *row.AvgHR != 105 || *row.MaxHR != 110 || *row.MinHR != 100 {
		t.Fatalf("phone figures = %+v", row)
	}
}

func TestOnlyStartsWithinTwoSecondsJoin(t *testing.T) {
	for name, tc := range map[string]struct {
		kind string
		gap  time.Duration
		want int
	}{
		"same instant":       {health.KindWorkout, 0, 1},
		"two seconds after":  {health.KindWorkout, 2 * time.Second, 1},
		"two seconds before": {health.KindWorkout, -2 * time.Second, 1},
		"just over":          {health.KindWorkout, 2*time.Second + time.Millisecond, 2},
		"a minute apart":     {health.KindWorkout, time.Minute, 2},
		"automatic activity": {health.KindAuto, 0, 2},
	} {
		t.Run(name, func(t *testing.T) {
			st := copyStore(t)
			seedStrapWorkout(t, st, tc.kind, copyStart, copyStart.Add(30*time.Second))
			start := copyStart.Add(tc.gap)
			savePhone(t, st, phoneSeed{client: "a", start: start, end: start.Add(30 * time.Second)})
			if served := servedDay(t, st); len(served) != tc.want {
				t.Fatalf("served %d entries, want %d", len(served), tc.want)
			}
		})
	}
}

func TestStrapCopyJoinsTheNearestPhoneWorkout(t *testing.T) {
	for name, tc := range map[string]struct {
		early, late time.Duration
		wantLate    bool
	}{
		"nearer one wins":     {-1500 * time.Millisecond, time.Second, true},
		"a tie goes to early": {-time.Second, time.Second, false},
	} {
		t.Run(name, func(t *testing.T) {
			st := copyStore(t)
			seedStrapWorkout(t, st, health.KindWorkout, copyStart, copyStart.Add(time.Hour))
			early := savePhone(t, st, phoneSeed{client: "early", start: copyStart.Add(tc.early), end: copyStart.Add(time.Hour)})
			late := savePhone(t, st, phoneSeed{client: "late", start: copyStart.Add(tc.late), end: copyStart.Add(time.Hour)})

			served := servedDay(t, st)
			wantServedIDs(t, served, early, late)
			if joined := served[1].Row.AerobicTE != nil; joined != tc.wantLate {
				t.Fatalf("late joined = %v, want %v", joined, tc.wantLate)
			}
			if joined := served[0].Row.AerobicTE != nil; joined == tc.wantLate {
				t.Fatalf("early joined = %v, want %v", joined, !tc.wantLate)
			}
		})
	}
}

func TestDeletedPhoneWorkoutHidesLaterStrapCopy(t *testing.T) {
	st := copyStore(t)
	ctx := context.Background()
	id := savePhone(t, st, phoneSeed{client: "a", start: copyStart, end: copyStart.Add(time.Hour)})
	mustTx(t, st, func(tx *Tx) error {
		_, err := tx.DeleteActivity(ctx, id, copyStart.Add(2*time.Hour))
		return err
	})
	seedStrapWorkout(t, st, health.KindWorkout, copyStart, copyStart.Add(time.Hour))
	wantServedIDs(t, servedDay(t, st))

	mustTx(t, st, func(tx *Tx) error {
		_, err := tx.RestoreActivity(ctx, id, copyStart.Add(3*time.Hour))
		return err
	})
	wantServedIDs(t, servedDay(t, st), id)
}

func TestTrimmedPhoneWorkoutKeepsHidingStrapCopy(t *testing.T) {
	st := copyStore(t)
	ctx := context.Background()
	seedStrapWorkout(t, st, health.KindWorkout, copyStart, copyStart.Add(time.Hour))
	id := savePhone(t, st, phoneSeed{client: "a", start: copyStart, end: copyStart.Add(time.Hour)})
	trimStart, trimEnd := copyStart.Add(10*time.Minute), copyStart.Add(40*time.Minute)
	mustTx(t, st, func(tx *Tx) error {
		_, err := tx.PutActivityEdit(ctx, id, trimStart, trimEnd, copyStart.Add(2*time.Hour))
		return err
	})

	served := servedDay(t, st)
	wantServedIDs(t, served, id)
	row, ok := served[0].StrapRow()
	if !ok || !row.StartedAt.Equal(trimStart) || !row.EndedAt.Equal(trimEnd) {
		t.Fatalf("strap copy under trim = %+v, %v", row, ok)
	}
}

func TestUnfinishedPhoneWorkoutLeavesStrapCopyUntilItFinishes(t *testing.T) {
	st := copyStore(t)
	strapID := seedStrapWorkout(t, st, health.KindWorkout, copyStart, copyStart.Add(time.Hour))
	savePhone(t, st, phoneSeed{client: "a", state: "paused", start: copyStart})
	wantServedIDs(t, servedDay(t, st), strapID)

	id := savePhone(t, st, phoneSeed{client: "a", start: copyStart, end: copyStart.Add(time.Hour)})
	wantServedIDs(t, servedDay(t, st), id)
}

func TestWorkoutCopiesJoinAcrossDayBoundary(t *testing.T) {
	midnight := health.Day(2026, time.December, 7)
	before, after := health.Day(2026, time.December, 6), midnight
	for name, tc := range map[string]struct {
		strap, phone time.Duration
		servedOn     time.Time
	}{
		"phone before midnight": {time.Second, -500 * time.Millisecond, before},
		"strap before midnight": {-time.Second, 500 * time.Millisecond, after},
	} {
		t.Run(name, func(t *testing.T) {
			st := copyStore(t)
			strapStart, phoneStart := midnight.Add(tc.strap), midnight.Add(tc.phone)
			seedStrapWorkout(t, st, health.KindWorkout, strapStart, strapStart.Add(time.Hour))
			id := savePhone(t, st, phoneSeed{client: "a", start: phoneStart, end: phoneStart.Add(time.Hour)})
			for _, day := range []time.Time{before, after} {
				rows, err := st.ListActivities(context.Background(),
					day.Format(health.DateLayout), day.Format(health.DateLayout))
				if err != nil {
					t.Fatalf("ListActivities: %v", err)
				}
				if !day.Equal(tc.servedOn) {
					if len(rows) != 0 {
						t.Fatalf("%s rows = %+v, want none", day.Format(health.DateLayout), rows)
					}
					continue
				}
				if len(rows) != 1 || rows[0].ID != id || rows[0].Row.AerobicTE == nil {
					t.Fatalf("%s rows = %+v, want the joined %s", day.Format(health.DateLayout), rows, id)
				}
			}
		})
	}
}

func TestCopiesOfDifferentLengthNeverServeTwice(t *testing.T) {
	long, short := copyStart.Add(time.Hour), copyStart.Add(time.Minute)
	for name, tc := range map[string]struct{ strapEnd, phoneEnd time.Time }{
		"strap kept running": {long, short},
		"strap stopped":      {short, long},
	} {
		t.Run(name, func(t *testing.T) {
			st := copyStore(t)
			seedStrapWorkout(t, st, health.KindWorkout, copyStart, tc.strapEnd)
			id := savePhone(t, st, phoneSeed{client: "a", start: copyStart, end: tc.phoneEnd})
			wantServedIDs(t, servedIn(t, st, copyStart.Add(30*time.Minute), copyStart.Add(2*time.Hour)), id)
		})
	}
}

func TestStrapIDOfAJoinedWorkoutIsGone(t *testing.T) {
	st := copyStore(t)
	ctx := context.Background()
	strapID := seedStrapWorkout(t, st, health.KindWorkout, copyStart, copyStart.Add(time.Hour))
	savePhone(t, st, phoneSeed{client: "a", start: copyStart, end: copyStart.Add(time.Hour)})

	got, err := st.GetServedActivity(ctx, strapID)
	if err != nil || got != nil {
		t.Fatalf("GetServedActivity(%s) = %+v, %v", strapID, got, err)
	}
	now := copyStart.Add(2 * time.Hour)
	for name, write := range map[string]func(*Tx) error{
		"delete": func(tx *Tx) error { _, err := tx.DeleteActivity(ctx, strapID, now); return err },
		"trim": func(tx *Tx) error {
			_, err := tx.PutActivityEdit(ctx, strapID, copyStart, copyStart.Add(time.Minute), now)
			return err
		},
		"restore": func(tx *Tx) error { _, err := tx.RestoreActivity(ctx, strapID, now); return err },
		"keep":    func(tx *Tx) error { _, err := tx.KeepActivity(ctx, strapID, now); return err },
		"dismiss": func(tx *Tx) error { return tx.DismissWorkoutSuggestion(ctx, strapID, now) },
	} {
		if err := st.WithTx(ctx, write); !errors.Is(err, ErrActivityNotFound) {
			t.Fatalf("%s of the strap id = %v, want ErrActivityNotFound", name, err)
		}
	}
}

func TestJoinedWorkoutRecoveryUsesThePhoneID(t *testing.T) {
	st := copyStore(t)
	ctx := context.Background()
	seedStrapWorkout(t, st, health.KindWorkout, copyStart, copyStart.Add(time.Hour))
	id := savePhone(t, st, phoneSeed{client: "a", start: copyStart, end: copyStart.Add(time.Hour - 30*time.Second)})
	end := copyStart.Add(time.Hour)
	seedCopySamples(t, st, copyStart, end.Add(-time.Minute), end)
	seedDaily(t, st, `INSERT INTO workout_effects (effect_time, recovery_min, end_time, fields, session_id, observed_at)
		VALUES ('2026-12-06T05:00:01Z', 90, `+strconv.FormatInt(end.Unix()+1, 10)+`, '{}', 'copies', now())`)

	inputs, err := st.ListRecoveryInputs(ctx, health.Day(2026, time.December, 6))
	if err != nil {
		t.Fatalf("ListRecoveryInputs: %v", err)
	}
	if len(inputs.Workouts) != 1 || inputs.Workouts[0].ID != id {
		t.Fatalf("recovery workouts = %+v, want %s", inputs.Workouts, id)
	}
	served, err := st.GetServedActivity(ctx, id)
	if err != nil || served == nil {
		t.Fatalf("GetServedActivity = %+v, %v", served, err)
	}
	figures, err := st.WorkoutRecovery(ctx, *served)
	if err != nil || figures.RecoveryHours == nil || *figures.RecoveryHours != 2 {
		t.Fatalf("WorkoutRecovery = %+v, %v", figures, err)
	}
}

func seedCopySamples(t *testing.T, st *Store, at ...time.Time) {
	t.Helper()
	for _, sampled := range at {
		if _, err := st.pool.Exec(context.Background(), `INSERT INTO workout_hr_samples
			(track_id, workout_started_at, sampled_at, bpm, session_id, observed_at)
			VALUES ($1, $2, $3, 130, 'copies', $3)`, copyStart.Unix(), copyStart, sampled); err != nil {
			t.Fatalf("seed strap sample: %v", err)
		}
	}
}

func TestJoinedWorkoutCountsOnce(t *testing.T) {
	st := copyStore(t)
	ctx := context.Background()
	seedStrapWorkout(t, st, health.KindWorkout, copyStart, copyStart.Add(time.Hour))
	id := savePhone(t, st, phoneSeed{client: "a", start: copyStart, end: copyStart.Add(time.Hour)})
	seedCopySamples(t, st, copyStart.Add(time.Minute), copyStart.Add(2*time.Minute))
	day := health.Day(2026, time.December, 6)

	counts := func() (activities, strapEnergy, phoneEnergy int) {
		mustTx(t, st, func(tx *Tx) error {
			rollupInputs, err := tx.ReadRollupInputs(ctx, day, day)
			if err != nil {
				return err
			}
			energy, err := tx.ReadEnergyInputs(ctx, day, day)
			if err != nil {
				return err
			}
			activities, strapEnergy, phoneEnergy = len(rollupInputs.Activities), len(energy.Workouts), len(energy.PhoneWorkouts)
			return nil
		})
		return
	}
	if a, s, p := counts(); a != 1 || s != 1 || p != 1 {
		t.Fatalf("inputs = %d activities, %d strap, %d phone", a, s, p)
	}
	loads, err := st.ServedWorkoutLoadInputs(ctx, day, day.AddDate(0, 0, 1))
	if err != nil {
		t.Fatalf("ServedWorkoutLoadInputs: %v", err)
	}
	if len(loads) != 1 || loads[0].ID != id || len(loads[0].Samples) != 2 {
		t.Fatalf("load inputs = %+v, want %s with the strap samples", loads, id)
	}

	mustTx(t, st, func(tx *Tx) error {
		_, err := tx.DeleteActivity(ctx, id, copyStart.Add(2*time.Hour))
		return err
	})
	if a, s, p := counts(); a != 0 || s != 0 || p != 0 {
		t.Fatalf("deleted inputs = %d activities, %d strap, %d phone", a, s, p)
	}
}

// TestUpdateKeepsStrapCopyOfADeletedPhoneWorkout runs the schema file that
// marks deletes made while both copies were listed apart.
func TestUpdateKeepsStrapCopyOfADeletedPhoneWorkout(t *testing.T) {
	st := copyStore(t)
	ctx := context.Background()
	conn, err := st.pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	exec(`ALTER TABLE activity_edits DROP COLUMN strap_copy_kept`)
	exec(`DELETE FROM schema_versions WHERE version >= 3`)
	deleteRow := func(id string) {
		exec(`INSERT INTO activity_edits (activity_id, deleted_at, updated_at) VALUES ($1, now(), now())`, id)
	}
	pair := func(client string, start time.Time) (phone, strap string) {
		strap = seedStrapWorkout(t, st, health.KindWorkout, start, start.Add(10*time.Minute))
		return savePhone(t, st, phoneSeed{client: client, start: start.Add(time.Second), end: start.Add(10 * time.Minute)}), strap
	}
	phone, strap := pair("strap-kept", copyStart)
	deleteRow(phone)
	bothPhone, bothStrap := pair("both-deleted", copyStart.Add(20*time.Minute))
	deleteRow(bothPhone)
	deleteRow(bothStrap)
	late := copyStart.Add(40 * time.Minute)
	deleteRow(savePhone(t, st, phoneSeed{client: "strap-later", start: late, end: late.Add(10 * time.Minute)}))
	strapDeletedPhone, strapDeleted := pair("phone-kept", copyStart.Add(time.Hour))
	deleteRow(strapDeleted)

	if applied, err := schema.Migrate(ctx, conn.Conn()); err != nil || applied != 1 {
		t.Fatalf("migrate: applied %d, err %v", applied, err)
	}
	seedStrapWorkout(t, st, health.KindWorkout, late, late.Add(10*time.Minute))
	wantServedIDs(t, servedDay(t, st), strap, strapDeletedPhone)
	if served, err := st.GetServedActivity(ctx, strap); err != nil || served == nil {
		t.Fatalf("strap copy = %v, err %v, want it served", served, err)
	}

	mustTx(t, st, func(tx *Tx) error {
		_, err := tx.RestoreActivity(ctx, phone, copyStart.Add(3*time.Hour))
		return err
	})
	wantServedIDs(t, servedDay(t, st), phone, strapDeletedPhone)
	mustTx(t, st, func(tx *Tx) error {
		_, err := tx.DeleteActivity(ctx, phone, copyStart.Add(4*time.Hour))
		return err
	})
	wantServedIDs(t, servedDay(t, st), strapDeletedPhone)
}

func TestReplayedActivityEditKeepsStrapCopyMark(t *testing.T) {
	st := copyStore(t)
	ctx := context.Background()
	at := copyStart
	want := ActivityEdit{ActivityID: "act_0123456789abcdef", DeletedAt: &at, UpdatedAt: at, StrapCopyKept: true}
	mustTx(t, st, func(tx *Tx) error { return tx.PutActivityEditRow(ctx, want) })
	edits, err := st.ListActivityEdits(ctx)
	if err != nil || len(edits) != 1 || !edits[0].StrapCopyKept {
		t.Fatalf("edits = %+v, err %v, want the mark kept", edits, err)
	}
}
