package health

import (
	"math"
	"slices"
	"strconv"
)

// RoundHalfUp rounds x to the nearest integer with halves rounded up.
func RoundHalfUp(x float64) int {
	return int(math.Floor(x + 0.5))
}

// DurationText writes minutes as "45 min", "8 h" or "5 h 5 min".
func DurationText(mins int) string { return SecondsText(mins * 60) }

// SecondsText is DurationText to the second, such as "4 min 30 s".
func SecondsText(secs int) string {
	if secs < 0 {
		return "-" + SecondsText(-secs)
	}
	text := ""
	for _, part := range [...]struct {
		count int
		unit  string
	}{{secs / 3600, " h"}, {secs / 60 % 60, " min"}, {secs % 60, " s"}} {
		if part.count > 0 {
			text += " " + strconv.Itoa(part.count) + part.unit
		}
	}
	if text == "" {
		return "0 min"
	}
	return text[1:]
}

// Median is the middle value, or the mean of the two middle values for an
// even count. It is 0 for no values. The input is not changed.
func Median(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sorted := slices.Clone(values)
	slices.Sort(sorted)
	n := len(sorted)
	if n%2 == 1 {
		return sorted[n/2]
	}
	return (sorted[n/2-1] + sorted[n/2]) / 2
}
