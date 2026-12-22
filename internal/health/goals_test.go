package health

import "testing"

func TestGoalBandThresholds(t *testing.T) {
	cases := []struct {
		total, goal float64
		want        string
	}{
		{7, 10, BandLow},
		{8, 10, BandClose},
		{9, 10, BandClose},
		{10, 10, BandMet},
		{799, 1000, BandLow},
		{800, 1000, BandClose},
		{1000, 1000, BandMet},
	}
	for _, tc := range cases {
		if got := GoalBand(tc.total, tc.goal); got != tc.want {
			t.Fatalf("GoalBand(%v, %v) = %q, want %q", tc.total, tc.goal, got, tc.want)
		}
	}
}

func TestGoalLimitsAllowOnlyOnStepValuesInRange(t *testing.T) {
	limits := GoalLimits()
	for name, limit := range map[string]GoalLimit{
		"steps":           limits.Steps,
		"sleepMin":        limits.SleepMin,
		"activeHours":     limits.ActiveHours,
		"workoutsPerWeek": limits.WorkoutsPerWeek,
		"activeKcal":      limits.ActiveKcal,
	} {
		if !limit.Allows(limit.Min) || !limit.Allows(limit.Max) {
			t.Fatalf("%s rejects an endpoint", name)
		}
		if limit.Allows(limit.Min-1) || limit.Allows(limit.Max+1) {
			t.Fatalf("%s accepts a value beyond its limits", name)
		}
		if limit.Step > 1 && limit.Allows(limit.Min+limit.Step/2) {
			t.Fatalf("%s accepts an off-step value", name)
		}
	}
}
