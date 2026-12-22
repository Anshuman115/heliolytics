package health

const (
	// CloseFraction is the share of the goal a total needs to read close.
	CloseFraction = 0.8
	BandMet       = "met"
	BandClose     = "close"
	BandLow       = "low"
)

// GoalBand is met at or above goal, close from 80 per cent of it, low below.
func GoalBand(total, goal float64) string {
	switch {
	case total >= goal:
		return BandMet
	case total >= goal*CloseFraction:
		return BandClose
	default:
		return BandLow
	}
}

type Goals[T any] struct {
	Steps           T `json:"steps"`
	SleepMin        T `json:"sleepMin"`
	ActiveHours     T `json:"activeHours"`
	WorkoutsPerWeek T `json:"workoutsPerWeek"`
	ActiveKcal      T `json:"activeKcal"`
}

type GoalLimit struct {
	Min  int32 `json:"min"`
	Max  int32 `json:"max"`
	Step int32 `json:"step"`
}

func GoalLimits() Goals[GoalLimit] {
	return Goals[GoalLimit]{
		Steps:           GoalLimit{Min: 1000, Max: 50000, Step: 500},
		SleepMin:        GoalLimit{Min: 300, Max: 720, Step: 15},
		ActiveHours:     GoalLimit{Min: 1, Max: 24, Step: 1},
		WorkoutsPerWeek: GoalLimit{Min: 1, Max: 14, Step: 1},
		ActiveKcal:      GoalLimit{Min: 100, Max: 2000, Step: 50},
	}
}

func (l GoalLimit) Allows(value int32) bool {
	return value >= l.Min && value <= l.Max && (value-l.Min)%l.Step == 0
}
