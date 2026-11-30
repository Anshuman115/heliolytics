package rollup

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store"
	"github.com/Anshuman115/heliolytics/internal/testutil"
)

const testMAC = "02:00:00:00:00:01"

var testCatalog = []byte(`{"chunked":[{"code":"0x01","roundStart":"2026-10-20T00:00:00","roundSegments":[]}]}`)

func openTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, _ := openTestStoreDSN(t)
	return st
}

func openTestStoreDSN(t *testing.T) (*store.Store, string) {
	t.Helper()
	dsn := testutil.NewDB(t)
	st, err := store.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(st.Close)
	return st, dsn
}

// seed stores one session whose observations were observed at endedAt.
func seed(t *testing.T, st *store.Store, sessionID string, endedAt time.Time, obs health.Observations) {
	t.Helper()
	ctx := context.Background()
	err := st.WithTx(ctx, func(tx *store.Tx) error {
		_, err := tx.WriteUpload(ctx, store.Upload{
			Meta: store.SessionMeta{
				ID:        sessionID,
				DeviceMAC: testMAC,
				StartedAt: testDay,
				EndedAt:   endedAt,
			},
			Catalog:      testCatalog,
			Blobs:        []store.RawBlob{{TypeCode: "0x01", Payload: []byte{0x01}}},
			Observations: obs,
		})
		return err
	})
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
}

func runRollup(t *testing.T, st *store.Store, in RunInput) {
	t.Helper()
	ctx := context.Background()
	if err := st.WithTx(ctx, func(tx *store.Tx) error {
		return runAt(ctx, tx, in, testDay)
	}); err != nil {
		t.Fatalf("run: %v", err)
	}
}

func TestRunPersistsHonestZeroStepsAndExactDomain(t *testing.T) {
	st := openTestStore(t)
	seed(t, st, "s1", testDay.Add(time.Hour), health.Observations{Steps: []health.StepSample{{At: at(9, 0), Steps: 0}}})
	runRollup(t, st, RunInput{
		TouchedDays: []time.Time{testDay.AddDate(0, 0, -1), testDay},
	})

	ctx := context.Background()
	days, err := st.ListDays(ctx, "2026-10-19", "2026-10-20")
	if err != nil {
		t.Fatalf("list days: %v", err)
	}
	if len(days) != 1 {
		t.Fatalf("daily rows = %d, want only the supported day", len(days))
	}
	if days[0].DayKey != "2026-10-20" {
		t.Fatalf("day key = %s, want 2026-10-20", days[0].DayKey)
	}
	if days[0].Steps == nil || *days[0].Steps != 0 {
		t.Fatalf("steps = %v, want the measured zero", days[0].Steps)
	}
	if len(days[0].ReadinessComponents) == 0 {
		t.Fatal("readiness explanation must persist even without inputs")
	}
	if days[0].ReadinessStatus == nil || *days[0].ReadinessStatus != "no_data" {
		t.Fatalf("readiness status = %v, want no_data", days[0].ReadinessStatus)
	}
}

func TestRunExcludesSnapshotHeartRateFromDailyMean(t *testing.T) {
	st := openTestStore(t)
	seed(t, st, "s1", testDay.Add(time.Hour), health.Observations{HeartRate: []health.HeartRateSample{
		{At: at(9, 0), Source: "0x01", BPM: 60},
		{At: at(9, 1), Source: "0x01", BPM: 80},
		{At: at(9, 0), Source: "0x46", BPM: 180},
	}})
	runRollup(t, st, RunInput{TouchedDays: []time.Time{testDay}})

	days, err := st.ListDays(context.Background(), "2026-10-20", "2026-10-20")
	if err != nil {
		t.Fatalf("list days: %v", err)
	}
	if len(days) != 1 {
		t.Fatalf("daily rows = %d, want 1", len(days))
	}
	if days[0].AvgHr == nil || *days[0].AvgHr != 70 {
		t.Fatalf("avg hr = %v, want 70", days[0].AvgHr)
	}
}

func TestRunRollsBackWithCallerFailure(t *testing.T) {
	st := openTestStore(t)
	seed(t, st, "s1", testDay.Add(time.Hour), health.Observations{Steps: []health.StepSample{{At: at(9, 0), Steps: 10}}})

	ctx := context.Background()
	forced := errors.New("forced failure")
	err := st.WithTx(ctx, func(tx *store.Tx) error {
		if err := runAt(ctx, tx, RunInput{TouchedDays: []time.Time{testDay}}, testDay); err != nil {
			return err
		}
		return forced
	})
	if !errors.Is(err, forced) {
		t.Fatalf("transaction error = %v, want the forced failure", err)
	}
	days, err := st.ListDays(ctx, "2026-10-20", "2026-10-20")
	if err != nil {
		t.Fatalf("list days: %v", err)
	}
	if len(days) != 0 {
		t.Fatalf("daily rows = %d, want none after a rollback", len(days))
	}
}

func TestRunDetectsAutoActivityAndCountsItsDay(t *testing.T) {
	st := openTestStore(t)
	steps := make([]health.StepSample, 0, 20)
	for i := range 20 {
		steps = append(steps, health.StepSample{At: at(9, i), Steps: 130})
	}
	seed(t, st, "s1", testDay.Add(time.Hour), health.Observations{Steps: steps})

	ctx := context.Background()
	err := st.WithTx(ctx, func(tx *store.Tx) error {
		return runAt(ctx, tx, RunInput{
			TouchedDays:       []time.Time{testDay},
			MutationIntervals: []health.InstantInterval{{From: at(9, 0), To: at(9, 20)}},
			Auto:              &AutoTrigger{SessionID: "s1", ObservedAt: at(9, 30)},
		}, testDay)
	})
	if err != nil {
		t.Fatalf("run: %v", err)
	}

	activities, err := st.ListActivities(ctx, "2026-10-20", "2026-10-20")
	if err != nil {
		t.Fatalf("list activities: %v", err)
	}
	if len(activities) != 1 {
		t.Fatalf("activities = %d, want the single detected session", len(activities))
	}
	if activities[0].Row.Kind != "auto" {
		t.Fatalf("kind = %s, want auto", activities[0].Row.Kind)
	}
	if activities[0].DurationSec != 1200 {
		t.Fatalf("duration = %d, want 1200 seconds", activities[0].DurationSec)
	}

	days, err := st.ListDays(ctx, "2026-10-20", "2026-10-20")
	if err != nil {
		t.Fatalf("list days: %v", err)
	}
	if len(days) != 1 {
		t.Fatalf("daily rows = %d, want 1", len(days))
	}
	if days[0].AutoActivityCount != 1 || days[0].WorkoutCount != 0 {
		t.Fatalf("counts = %d/%d, want 1 auto and 0 workouts",
			days[0].AutoActivityCount, days[0].WorkoutCount)
	}
}

func TestRunWithoutAutoTriggerSkipsDetection(t *testing.T) {
	st := openTestStore(t)
	steps := make([]health.StepSample, 0, 20)
	for i := range 20 {
		steps = append(steps, health.StepSample{At: at(9, i), Steps: 130})
	}
	seed(t, st, "s1", testDay.Add(time.Hour), health.Observations{Steps: steps})

	ctx := context.Background()
	err := st.WithTx(ctx, func(tx *store.Tx) error {
		return runAt(ctx, tx, RunInput{TouchedDays: []time.Time{testDay}}, testDay)
	})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	activities, err := st.ListActivities(ctx, "2026-10-20", "2026-10-20")
	if err != nil {
		t.Fatalf("list activities: %v", err)
	}
	if len(activities) != 0 {
		t.Fatalf("activities = %d, want none without an auto trigger", len(activities))
	}
}

func TestRunReadsSleepHaloSamplesAcrossMidnight(t *testing.T) {
	st := openTestStore(t)
	sleep := health.SleepRow{
		StartedAt: at(-2, 0),
		EndedAt:   at(1, 0),
		DayKey:    health.DayOf(testDay),
		Score:     new(80),
		TotalMins: 170,
		DeepMins:  60,
		RemMins:   50,
		LightMins: 60,
		WakeMins:  10,
	}
	hr := make([]health.HeartRateSample, 0, 180)
	for i := range 180 {
		hr = append(hr, health.HeartRateSample{
			At:     at(-2, 0).Add(time.Duration(i) * time.Minute),
			Source: health.TypeActivity,
			BPM:    52,
		})
	}
	seed(t, st, "s1", testDay.Add(time.Hour), health.Observations{
		Sleep:     []health.SleepRow{sleep},
		HeartRate: hr,
	})
	runRollup(t, st, RunInput{TouchedDays: []time.Time{testDay}})

	days, err := st.ListDays(context.Background(), "2026-10-20", "2026-10-20")
	if err != nil {
		t.Fatalf("list days: %v", err)
	}
	if len(days) != 1 {
		t.Fatalf("daily rows = %d, want 1", len(days))
	}
	if days[0].RestingHr == nil || *days[0].RestingHr != 52 {
		t.Fatalf("resting hr = %v, want 52 from the previous evening's halo", days[0].RestingHr)
	}
	if days[0].SleepScore == nil || *days[0].SleepScore != 80 {
		t.Fatalf("sleep score = %v, want 80", days[0].SleepScore)
	}
	if days[0].TimeInBedMins == nil || *days[0].TimeInBedMins != 180 {
		t.Fatalf("time in bed = %v, want 180", days[0].TimeInBedMins)
	}
}
