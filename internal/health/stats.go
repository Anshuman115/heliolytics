package health

import (
	"fmt"
	"math"
	"slices"
)

// RoundHalfUp rounds x to the nearest integer with halves rounded up.
func RoundHalfUp(x float64) int {
	return int(math.Floor(x + 0.5))
}

// DurationText writes minutes as "45 min", "8 h" or "6 h 17 min".
func DurationText(mins int) string {
	if mins < 0 {
		return "-" + DurationText(-mins)
	}
	switch hours, rest := mins/60, mins%60; {
	case hours == 0:
		return fmt.Sprintf("%d min", rest)
	case rest == 0:
		return fmt.Sprintf("%d h", hours)
	default:
		return fmt.Sprintf("%d h %d min", hours, rest)
	}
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
