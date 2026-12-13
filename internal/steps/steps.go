// Package steps derives the steps screen of one IST day from eligible step
// minutes: hourly buckets, the first goal crossing, the usual progress by the
// same hour and thirty daily totals.
package steps

import (
	"sort"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

const (
	// HistoryDays is the window of recorded days before the requested day
	// that the usual-by-now median reads.
	HistoryDays = 42
	// TotalsDays is the number of days in the thirty-day strip.
	TotalsDays = 30
	// CloseFraction is the share of the goal a day needs to read close.
	CloseFraction = 0.8
)

// Band is the dot weight of one daily total.
type Band string

const (
	BandMet   Band = "met"
	BandClose Band = "close"
	BandLow   Band = "low"
)

// Total is one recorded day of the thirty-day strip.
type Total struct {
	DayKey string
	Steps  int
	Band   *Band
}

// Day is the derived steps screen of one IST day.
type Day struct {
	DayKey     string
	Hourly     []int
	Goal       *int
	GoalMetAt  *time.Time
	UsualByNow *int
	Totals30   []Total
	AsOfAt     *time.Time
}

// Compute derives the day from eligible step minutes, the saved steps goal
// (nil when unsaved) and the request instant. Samples outside the requested
// day or after the instant are ignored.
func Compute(day time.Time, samples []health.StepSample, goal *int, now time.Time) Day {
	out := Day{DayKey: day.Format(health.DateLayout)}
	end := day.AddDate(0, 0, 1)

	hourlyByDay := map[string][]int{}
	var current []health.StepSample
	hourly := make([]int, 24)
	for _, sample := range samples {
		at := sample.At
		if at.After(now) {
			continue
		}
		local := at.In(health.IST)
		key := health.DayOf(at).Format(health.DateLayout)
		hours := hourlyByDay[key]
		if hours == nil {
			hours = make([]int, 24)
		}
		hours[local.Hour()] += sample.Steps
		hourlyByDay[key] = hours
		if at.Before(day) || !at.Before(end) {
			continue
		}
		current = append(current, sample)
		hourly[local.Hour()] += sample.Steps
		if out.AsOfAt == nil || at.After(*out.AsOfAt) {
			out.AsOfAt = new(at)
		}
	}

	if len(current) > 0 {
		out.Hourly = hourly
	}
	if goal != nil {
		out.Goal = new(*goal)
		out.GoalMetAt = firstCrossing(current, *goal)
	}
	out.UsualByNow = usualByNow(hourlyByDay, day, now)
	out.Totals30 = totals30(hourlyByDay, day, goal)
	return out
}

// firstCrossing returns the earliest minute whose cumulative steps reach the
// goal. Samples arrive oldest first.
func firstCrossing(samples []health.StepSample, goal int) *time.Time {
	if len(samples) == 0 {
		return nil
	}
	ordered := append([]health.StepSample(nil), samples...)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].At.Before(ordered[j].At) })
	running := 0
	for _, sample := range ordered {
		running += sample.Steps
		if running >= goal {
			return new(sample.At)
		}
	}
	return nil
}

// usualByNow is the median cumulative steps through the end of the current
// IST hour over the recorded days of the prior six weeks. It is nil without a
// recorded day.
func usualByNow(hourlyByDay map[string][]int, day, now time.Time) *int {
	hour := now.In(health.IST).Hour()
	values := make([]int, 0, HistoryDays)
	for offset := 1; offset <= HistoryDays; offset++ {
		hours, ok := hourlyByDay[day.AddDate(0, 0, -offset).Format(health.DateLayout)]
		if !ok {
			continue
		}
		cumulative := 0
		for h := 0; h <= hour; h++ {
			cumulative += hours[h]
		}
		values = append(values, cumulative)
	}
	if len(values) == 0 {
		return nil
	}
	sort.Ints(values)
	n := len(values)
	if n%2 == 1 {
		return new(values[n/2])
	}
	return new((values[n/2-1] + values[n/2] + 1) / 2)
}

// totals30 lists the recorded days of the thirty-day strip ending on the
// requested day, oldest first. A day with no eligible observation is omitted.
func totals30(hourlyByDay map[string][]int, day time.Time, goal *int) []Total {
	out := make([]Total, 0, TotalsDays)
	for offset := TotalsDays - 1; offset >= 0; offset-- {
		key := day.AddDate(0, 0, -offset).Format(health.DateLayout)
		hours, ok := hourlyByDay[key]
		if !ok {
			continue
		}
		total := 0
		for _, steps := range hours {
			total += steps
		}
		out = append(out, Total{DayKey: key, Steps: total, Band: band(total, goal)})
	}
	return out
}

// band is met at or above the goal, close from 80 per cent of it, low below.
// It is nil without a saved goal.
func band(total int, goal *int) *Band {
	if goal == nil || *goal <= 0 {
		return nil
	}
	var value Band
	switch {
	case total >= *goal:
		value = BandMet
	case float64(total) >= float64(*goal)*CloseFraction:
		value = BandClose
	default:
		value = BandLow
	}
	return &value
}
