// Package maxhr resolves the maximum heart rate from profile and strap data.
// It performs no I/O.
package maxhr

import (
	"math"
	"slices"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

const (
	ModelVersion = "maxhr-1"

	SourceManual   = "manual"
	SourceLearned  = "learned"
	SourceAge      = "age"
	SourceStrap    = "strap"
	SourceFallback = "fallback"

	FallbackBPM = 190
	// Window is how far back minute heart rate is searched for a learned maximum.
	Window = 90 * 24 * time.Hour

	minAge, maxAge    = 10, 100
	minStrap          = 140
	maxStrap          = 225
	maxRaise          = 15.0
	neighbourWindow   = time.Minute
	neighbourBPM      = 10
	dailyAgreementBPM = 10
	pairBPM           = 3
)

// ZoneStartsPct are the default lower bounds of the five zones, in percent of the maximum.
var ZoneStartsPct = [5]int{50, 60, 70, 80, 90}

// Minute is one 0x01 minute heart rate reading.
type Minute struct {
	At  time.Time
	BPM int
}

// DailyMax is the strap's own exercise maximum for one IST day.
type DailyMax struct {
	Day time.Time
	BPM int
}

// Observations are the strap readings of the learning window.
type Observations struct {
	StrapMaxBPM *int
	Minutes     []Minute // ascending by At
	DailyMax    []DailyMax
}

type Input struct {
	ManualBPM *int
	Age       *int // completed years
	Observations
}

// Resolve returns the maximum heart rate in bpm and where it came from.
func Resolve(in Input) (int, string) {
	base, source := baseValue(in)
	if source == SourceManual {
		return int(base), source
	}
	if learned, ok := learnedValue(in.Minutes, in.DailyMax); ok && learned > base {
		return roundHalfUp(math.Min(learned, base+maxRaise)), SourceLearned
	}
	return roundHalfUp(base), source
}

func baseValue(in Input) (float64, string) {
	switch {
	case in.ManualBPM != nil && *in.ManualBPM >= health.MinMaxHR && *in.ManualBPM <= health.MaxMaxHR:
		return float64(*in.ManualBPM), SourceManual
	case in.Age != nil && *in.Age >= minAge && *in.Age <= maxAge:
		return 208 - 0.7*float64(*in.Age), SourceAge
	case in.StrapMaxBPM != nil && *in.StrapMaxBPM >= minStrap && *in.StrapMaxBPM <= maxStrap:
		return float64(*in.StrapMaxBPM), SourceStrap
	}
	return FallbackBPM, SourceFallback
}

func roundHalfUp(v float64) int { return int(math.Floor(v + 0.5)) }

// learnedValue is the lower of the first two adjacent daily maxima, highest
// first, that lie within pairBPM of each other.
func learnedValue(minutes []Minute, strap []DailyMax) (float64, bool) {
	perDay := dailyMinuteMax(minutes)
	for _, s := range strap {
		key := health.DayOf(s.Day).Unix()
		if m, ok := perDay[key]; ok && abs(s.BPM-m) <= dailyAgreementBPM && s.BPM > m {
			perDay[key] = s.BPM
		}
	}
	values := make([]int, 0, len(perDay))
	for _, v := range perDay {
		values = append(values, v)
	}
	slices.SortFunc(values, func(a, b int) int { return b - a })
	for i := 1; i < len(values); i++ {
		if values[i-1]-values[i] <= pairBPM {
			return float64(values[i]), true
		}
	}
	return 0, false
}

// dailyMinuteMax maps an IST day to its highest supported minute reading.
func dailyMinuteMax(minutes []Minute) map[int64]int {
	out := make(map[int64]int)
	for i, m := range minutes {
		if !supported(minutes, i) {
			continue
		}
		key := health.DayOf(m.At).Unix()
		if m.BPM > out[key] {
			out[key] = m.BPM
		}
	}
	return out
}

// supported reports whether another reading within neighbourWindow is within
// neighbourBPM of minutes[i].
func supported(minutes []Minute, i int) bool {
	m := minutes[i]
	for j := i - 1; j >= 0 && m.At.Sub(minutes[j].At) <= neighbourWindow; j-- {
		if abs(m.BPM-minutes[j].BPM) <= neighbourBPM {
			return true
		}
	}
	for j := i + 1; j < len(minutes) && minutes[j].At.Sub(m.At) <= neighbourWindow; j++ {
		if abs(m.BPM-minutes[j].BPM) <= neighbourBPM {
			return true
		}
	}
	return false
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
