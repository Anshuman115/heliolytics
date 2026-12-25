package notes

import (
	"math"
	"slices"
)

const (
	weekDays     = 7
	weekMinDays  = 4
	monthDays    = 30
	monthMinDays = 20
	halfYearDays = 180
	partMinDays  = 14
	yearPart     = 13

	// minPoints is one hour of five-minute readings.
	minPoints = 12
)

// Series is one value per IST day, oldest first, ending on the note's day.
type Series []*float64

func (s Series) today() (float64, bool) {
	if len(s) == 0 || s[len(s)-1] == nil {
		return 0, false
	}
	return *s[len(s)-1], true
}

// before drops the newest n days.
func (s Series) before(n int) Series { return s[:max(len(s)-n, 0)] }

// last returns the recorded values of the newest n days, or none when fewer
// than least days have one.
func (s Series) last(n, least int) []float64 {
	var out []float64
	for _, value := range s[max(len(s)-n, 0):] {
		if value != nil {
			out = append(out, *value)
		}
	}
	if len(out) < least {
		return nil
	}
	return out
}

// shift is the mean of the newest 90 days minus the mean of the 90 before.
func (s Series) shift() (float64, bool) {
	later := s.last(halfYearDays/2, partMinDays)
	earlier := s.before(halfYearDays/2).last(halfYearDays/2, partMinDays)
	if later == nil || earlier == nil {
		return 0, false
	}
	return tidy(mean(later) - mean(earlier)), true
}

func mean(values []float64) float64 {
	sum := 0.0
	for _, value := range values {
		sum += value
	}
	return sum / float64(len(values))
}

func span(values []float64) float64 {
	return tidy(slices.Max(values) - slices.Min(values))
}

func count(values []float64, match func(float64) bool) int {
	n := 0
	for _, value := range values {
		if match(value) {
			n++
		}
	}
	return n
}

// tidy removes float noise so a difference on a limit counts as on it.
func tidy(v float64) float64 { return math.Round(v*1000) / 1000 }
