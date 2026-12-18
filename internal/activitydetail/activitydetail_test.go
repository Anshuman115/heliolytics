package activitydetail

import (
	"reflect"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func intPtr(v int) *int           { return &v }
func floatPtr(v float64) *float64 { return &v }

func TestBoundsRoundsPercentOfMaxHeartRate(t *testing.T) {
	cases := []struct {
		name     string
		maxHr    int
		starts   [5]int
		expected [5]int
	}{
		{"default exact", 200, [5]int{50, 60, 70, 80, 90}, [5]int{100, 120, 140, 160, 180}},
		{"default halves round up", 183, [5]int{50, 60, 70, 80, 90}, [5]int{92, 110, 128, 146, 165}},
		{"custom starts", 190, [5]int{40, 55, 65, 75, 85}, [5]int{76, 105, 124, 143, 162}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Bounds(tc.maxHr, tc.starts); got != tc.expected {
				t.Fatalf("Bounds(%d, %v) = %v, want %v", tc.maxHr, tc.starts, got, tc.expected)
			}
		})
	}
}

func TestZonesClampDwellSortAndServeSixOrdinals(t *testing.T) {
	base := time.Date(2026, 12, 6, 4, 0, 0, 0, time.UTC)
	starts := [5]int{50, 60, 70, 80, 90}
	starts2 := [5]int{40, 55, 65, 75, 85}
	at := func(sec int) time.Time { return base.Add(time.Duration(sec) * time.Second) }

	cases := []struct {
		name     string
		maxHr    int
		starts   [5]int
		samples  []Sample
		expected []Zone
	}{
		{
			name:     "no samples is empty",
			maxHr:    200,
			starts:   starts,
			samples:  nil,
			expected: []Zone{},
		},
		{
			name:   "dwell clamps at five seconds and last sample is one",
			maxHr:  200,
			starts: starts,
			samples: []Sample{
				{At: at(0), BPM: 90},
				{At: at(10), BPM: 100},
				{At: at(12), BPM: 125},
				{At: at(25), BPM: 145},
				{At: at(26), BPM: 170},
				{At: at(29), BPM: 185},
			},
			expected: []Zone{{0, 5}, {1, 2}, {2, 5}, {3, 1}, {4, 3}, {5, 1}},
		},
		{
			name:   "unsorted samples are sorted before dwell",
			maxHr:  200,
			starts: starts,
			samples: []Sample{
				{At: at(20), BPM: 150},
				{At: at(0), BPM: 90},
				{At: at(10), BPM: 100},
			},
			expected: []Zone{{0, 5}, {1, 5}, {2, 0}, {3, 1}, {4, 0}, {5, 0}},
		},
		{
			name:   "zone bounds use rounded max hr percentages",
			maxHr:  183,
			starts: [5]int{50, 60, 70, 80, 90},
			samples: []Sample{
				{At: at(0), BPM: 91},  // zone 0, below 92
				{At: at(1), BPM: 92},  // zone 1
				{At: at(2), BPM: 110}, // zone 2
				{At: at(3), BPM: 128}, // zone 3
				{At: at(4), BPM: 146}, // zone 4
				{At: at(5), BPM: 165}, // zone 5
			},
			expected: []Zone{{0, 1}, {1, 1}, {2, 1}, {3, 1}, {4, 1}, {5, 1}},
		},
		{
			name:   "custom zone starts",
			maxHr:  190,
			starts: starts2,
			samples: []Sample{
				{At: at(0), BPM: 75},  // zone 0
				{At: at(1), BPM: 76},  // zone 1
				{At: at(2), BPM: 105}, // zone 2
				{At: at(3), BPM: 124}, // zone 3
				{At: at(4), BPM: 143}, // zone 4
				{At: at(5), BPM: 162}, // zone 5
			},
			expected: []Zone{{0, 1}, {1, 1}, {2, 1}, {3, 1}, {4, 1}, {5, 1}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Zones(tc.samples, tc.maxHr, tc.starts)
			if !reflect.DeepEqual(got, tc.expected) {
				t.Fatalf("Zones = %v, want %v", got, tc.expected)
			}
		})
	}
}

func TestSplitsWithInterleavedHRSamplesAndPause(t *testing.T) {
	base := time.Date(2026, 12, 6, 4, 0, 0, 0, time.UTC)
	at := func(sec int) time.Time { return base.Add(time.Duration(sec) * time.Second) }
	starts := [5]int{50, 60, 70, 80, 90}

	noDistance := Splits([]TrackSample{
		{At: at(0), HR: intPtr(120)},
		{At: at(60), HR: intPtr(140)},
	}, nil, base, at(120), 200, starts)
	if noDistance != nil {
		t.Fatalf("no distance samples = %v, want nil", noDistance)
	}

	pauseEnd := at(35)
	overlapEnd := at(100)
	hrOnly := intPtr(190)
	track := []TrackSample{
		{At: at(0), HR: intPtr(120), DistanceM: intPtr(0)},
		{At: at(10), HR: hrOnly},
		{At: at(20), HR: intPtr(130), DistanceM: intPtr(600)},
		{At: at(40), HR: intPtr(140), DistanceM: intPtr(1000)},
		{At: at(55), HR: intPtr(150), DistanceM: intPtr(1200)},
		{At: at(75), HR: intPtr(160), DistanceM: intPtr(2005)},
	}
	got := Splits(track, []health.Pause{
		{StartedAt: at(25), EndedAt: &pauseEnd},
	}, base, at(200), 200, starts)

	zone2 := 2
	zone3 := 3
	want := []Split{
		{Km: 1, Sec: 30, Zone: &zone2},
		{Km: 2, Sec: 35, Zone: &zone3},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Splits = %+v, want %+v", got, want)
	}

	noHR := Splits([]TrackSample{
		{At: at(0), DistanceM: intPtr(0)},
		{At: at(90), DistanceM: intPtr(1000)},
	}, nil, base, at(120), 200, starts)
	wantNoHR := []Split{{Km: 1, Sec: 90, Zone: nil}}
	if !reflect.DeepEqual(noHR, wantNoHR) {
		t.Fatalf("splits without HR = %+v, want %+v", noHR, wantNoHR)
	}

	partial := Splits([]TrackSample{
		{At: at(0), HR: intPtr(140), DistanceM: intPtr(0)},
		{At: at(60), HR: intPtr(150), DistanceM: intPtr(1000)},
	}, []health.Pause{{StartedAt: at(50), EndedAt: &overlapEnd}}, base, at(100), 200, starts)
	zone3b := 3
	wantPartial := []Split{{Km: 1, Sec: 50, Zone: &zone3b}}
	if !reflect.DeepEqual(partial, wantPartial) {
		t.Fatalf("partial pause split = %+v, want %+v", partial, wantPartial)
	}
}

func TestLiftKgAndCompareToLast(t *testing.T) {
	liftCases := []struct {
		name   string
		sets   []LiftSet
		expect *float64
	}{
		{"none", nil, nil},
		{"weighted sets", []LiftSet{{Kg: floatPtr(40), Reps: intPtr(10)}, {Kg: floatPtr(45), Reps: intPtr(8)}}, floatPtr(760)},
		{"incomplete sets ignored", []LiftSet{{Kg: nil, Reps: intPtr(10)}, {Kg: floatPtr(60), Reps: intPtr(5)}}, floatPtr(300)},
		{"no complete set", []LiftSet{{Kg: floatPtr(60), Reps: nil}}, nil},
	}
	for _, tc := range liftCases {
		t.Run(tc.name, func(t *testing.T) {
			got := LiftKg(tc.sets)
			if (got == nil) != (tc.expect == nil) || (got != nil && *got != *tc.expect) {
				t.Fatalf("LiftKg = %v, want %v", got, tc.expect)
			}
		})
	}

	prev := WorkoutCompare{
		ID: "act_prev", DayKey: "2026-11-27", DurationSec: 1500,
		DistanceM: intPtr(4000), AvgHR: intPtr(146),
		Sets: []LiftSet{{Kg: floatPtr(40), Reps: intPtr(10)}},
	}
	cur := WorkoutCompare{
		ID: "act_cur", DayKey: "2026-12-06", DurationSec: 1800,
		DistanceM: intPtr(5000), AvgHR: intPtr(150),
		Sets: []LiftSet{{Kg: floatPtr(50), Reps: intPtr(10)}, {Kg: floatPtr(60), Reps: intPtr(5)}},
	}
	got := CompareWorkouts(cur, prev)
	if got == nil {
		t.Fatal("CompareWorkouts returned nil")
	}
	if got.ID != "act_prev" || got.DayKey != "2026-11-27" || got.DistanceM == nil || *got.DistanceM != 4000 ||
		got.PaceDeltaSec == nil || *got.PaceDeltaSec != -15 ||
		got.AvgHrDelta == nil || *got.AvgHrDelta != 4 ||
		got.LiftedKgDelta == nil || *got.LiftedKgDelta != 400 ||
		got.Label != nil {
		t.Fatalf("compare = %+v, want id/dayKey/distance, -15, 4, 400 and nil label", got)
	}

	minimalPrev := WorkoutCompare{ID: "x", DayKey: "2026-11-27", DurationSec: 1000}
	minimalCur := WorkoutCompare{ID: "y", DurationSec: 1100}
	minimal := CompareWorkouts(minimalCur, minimalPrev)
	if minimal.PaceDeltaSec != nil || minimal.AvgHrDelta != nil || minimal.LiftedKgDelta != nil ||
		minimal.DistanceM != nil || minimal.ID != "x" {
		t.Fatalf("minimal compare = %+v, want null deltas", minimal)
	}
	zeroPrev := WorkoutCompare{ID: "x", DurationSec: 1000, DistanceM: intPtr(0)}
	zeroCur := WorkoutCompare{ID: "y", DurationSec: 1100, DistanceM: intPtr(3000)}
	if got := CompareWorkouts(zeroCur, zeroPrev); got.PaceDeltaSec != nil {
		t.Fatalf("zero distance pace delta = %v, want nil", *got.PaceDeltaSec)
	}

	roundPrev := WorkoutCompare{ID: "x", DurationSec: 1100, DistanceM: intPtr(3000)}
	roundCur := WorkoutCompare{ID: "y", DurationSec: 1000, DistanceM: intPtr(3000)}
	if got := CompareWorkouts(roundCur, roundPrev); got.PaceDeltaSec == nil || *got.PaceDeltaSec != -33 {
		t.Fatalf("rounded pace delta = %v, want -33", got.PaceDeltaSec)
	}
}

func TestLoadUsualAveragesPriorThirtyDaysWithLoads(t *testing.T) {
	started := time.Date(2026, 12, 6, 4, 0, 0, 0, time.UTC)
	cutoff := started.Add(-30 * 24 * time.Hour)
	workouts := []LoadWorkout{
		{StartedAt: cutoff, Load: floatPtr(8)},
		{StartedAt: cutoff.Add(-time.Second), Load: floatPtr(100)},
		{StartedAt: started.Add(-time.Hour), Load: floatPtr(12)},
		{StartedAt: started.Add(-48 * time.Hour), Load: nil},
		{StartedAt: started, Load: floatPtr(99)},
		{StartedAt: started.Add(time.Hour), Load: floatPtr(77)},
	}
	got := LoadUsual(started, workouts)
	if got == nil || *got != 10 {
		t.Fatalf("LoadUsual = %v, want 10", got)
	}
	if got := LoadUsual(started, []LoadWorkout{{StartedAt: started.Add(-time.Hour), Load: nil}}); got != nil {
		t.Fatalf("LoadUsual with no loads = %v, want nil", got)
	}
	if got := LoadUsual(started, nil); got != nil {
		t.Fatalf("LoadUsual empty = %v, want nil", got)
	}
}
