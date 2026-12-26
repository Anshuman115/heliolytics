package briefs

import (
	"context"
	"time"
)

// Facts reads the numbers of a brief from the functions behind the screens.
type Facts interface {
	// WeekStart returns the first day of the week that holds day.
	WeekStart(ctx context.Context, day time.Time) (time.Time, error)
	Morning(ctx context.Context, day time.Time) (Morning, error)
	Week(ctx context.Context, start time.Time) (Week, error)
}

// Morning is the night that ends on a day. SleepEnd is nil without a main
// sleep.
type Morning struct {
	SleepEnd *time.Time
	Scored   bool
	Input    MorningInput
}

type Week struct {
	RecordedDays int
	Input        WeekInput
}

// MorningInput and WeekInput are all the model gets. A null was not measured.
// A key ending in Min, or a unit of min, marks minutes for the number check.
type MorningInput struct {
	Weekday   string    `json:"weekday"`
	Readiness Readiness `json:"readiness"`
	LastNight Night     `json:"lastNight"`
	Signals   []Signal  `json:"overnightSignals"`
	Yesterday Yesterday `json:"yesterday"`
}

type Readiness struct {
	Score   *int    `json:"score"`
	Average *int    `json:"averageBefore"`
	Band    *string `json:"band"`
	Verdict *string `json:"verdict"`
}

type Night struct {
	FellAsleep string `json:"fellAsleep"`
	WokeUp     string `json:"wokeUp"`
	AsleepMin  *int   `json:"asleepMin"`
	NeedMin    *int   `json:"needMin"`
	ShortByMin *int   `json:"shortOfNeedMin"`
	SleepScore *int   `json:"sleepScore"`
}

type Signal struct {
	Name      string   `json:"name"`
	Unit      string   `json:"unit"`
	Value     float64  `json:"value"`
	UsualLow  *float64 `json:"usualLow"`
	UsualHigh *float64 `json:"usualHigh"`
	Against   *string  `json:"comparedWithUsual"`
}

type Yesterday struct {
	TrainingLoad *float64 `json:"trainingLoad"`
	Workouts     *int     `json:"workouts"`
	Steps        *int     `json:"steps"`
	JournalTags  []string `json:"journalTags"`
}

type WeekInput struct {
	RecordedDays        int       `json:"recordedDays"`
	Averages            []Average `json:"averages"`
	Workouts            *int      `json:"workouts"`
	WorkoutsWeekBefore  *int      `json:"workoutsWeekBefore"`
	ActiveMin           *int      `json:"activeMin"`
	ActiveWeekBeforeMin *int      `json:"activeWeekBeforeMin"`
	StepGoalDays        *int      `json:"stepGoalDays"`
	BusiestDay          *Busiest  `json:"busiestDay"`
}

// Average is one metric over the week. WeekBefore and Change are null when
// either week has too few days to compare.
type Average struct {
	Name       string   `json:"name"`
	Unit       string   `json:"unit"`
	Days       int      `json:"days"`
	Average    float64  `json:"average"`
	WeekBefore *float64 `json:"weekBefore"`
	Change     *float64 `json:"change"`
}

type Busiest struct {
	Weekday string `json:"weekday"`
	Steps   int    `json:"steps"`
}
