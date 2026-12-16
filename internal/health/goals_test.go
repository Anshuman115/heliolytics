package health

import "testing"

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
