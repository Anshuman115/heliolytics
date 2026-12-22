// Package floors derives one IST day of floors from served 0x58 minutes.
package floors

import (
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

const (
	Goal       = 10
	TotalsDays = 30
)

type Minute struct {
	At     time.Time
	Floors int
}

type Hour struct {
	Hour   int `json:"hour"`
	Floors int `json:"floors"`
}

type DailyTotal struct {
	DayKey string
	Floors int
}

type Total struct {
	DayKey         string `json:"dayKey"`
	Floors         int    `json:"floors"`
	Classification string `json:"classification"`
}

type Day struct {
	DayKey    string
	Total     *int
	Goal      int
	GoalMetAt *time.Time
	AsOfAt    *time.Time
	Hourly    []Hour
	Totals30  []Total
}

// Compute derives the day from served minutes oldest first and the daily totals
// of the thirty-day window, oldest first.
func Compute(day time.Time, minutes []Minute, daily []DailyTotal) Day {
	day = health.DayOf(day)
	out := Day{
		DayKey:   day.Format(health.DateLayout),
		Goal:     Goal,
		Hourly:   []Hour{},
		Totals30: make([]Total, 0, len(daily)),
	}
	for _, total := range daily {
		out.Totals30 = append(out.Totals30, Total{
			DayKey:         total.DayKey,
			Floors:         total.Floors,
			Classification: health.GoalBand(float64(total.Floors), float64(Goal)),
		})
	}
	if len(minutes) == 0 {
		return out
	}
	hourly := make([]int, 24)
	sum := 0
	running := 0
	for _, minute := range minutes {
		sum += minute.Floors
		running += minute.Floors
		hourly[minute.At.In(health.IST).Hour()] += minute.Floors
		if out.AsOfAt == nil || minute.At.After(*out.AsOfAt) {
			at := minute.At
			out.AsOfAt = &at
		}
		if out.GoalMetAt == nil && running >= Goal {
			at := minute.At
			out.GoalMetAt = &at
		}
	}
	out.Total = &sum
	for hour, value := range hourly {
		out.Hourly = append(out.Hourly, Hour{Hour: hour, Floors: value})
	}
	return out
}
