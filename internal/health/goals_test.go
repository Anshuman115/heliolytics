package health

import "testing"

func TestGoalLimitsMatchTheAppControls(t *testing.T) {
	limits := GoalLimits()
	cases := []struct {
		name  string
		limit GoalLimit
		min   int32
		max   int32
		step  int32
	}{
		{"steps", limits.Steps, 1000, 50000, 500},
		{"sleepMin", limits.SleepMin, 300, 720, 15},
		{"activeHours", limits.ActiveHours, 1, 24, 1},
		{"workoutsPerWeek", limits.WorkoutsPerWeek, 1, 14, 1},
		{"activeKcal", limits.ActiveKcal, 100, 2000, 50},
	}
	for _, tc := range cases {
		if tc.limit.Min != tc.min || tc.limit.Max != tc.max || tc.limit.Step != tc.step {
			t.Fatalf("%s = %+v, want %d..%d/%d", tc.name, tc.limit, tc.min, tc.max, tc.step)
		}
		if !tc.limit.Allows(tc.min) || !tc.limit.Allows(tc.max) {
			t.Fatalf("%s rejects an endpoint", tc.name)
		}
		if tc.limit.Allows(tc.min-1) || tc.limit.Allows(tc.max+1) {
			t.Fatalf("%s accepts a value beyond its limits", tc.name)
		}
		if tc.limit.Allows(tc.min+tc.step/2) && tc.step > 1 {
			t.Fatalf("%s accepts an off-step value", tc.name)
		}
	}
}
