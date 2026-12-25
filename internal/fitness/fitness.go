// Package fitness holds the VO2 max reference tables, the weekly profile
// estimate and the choice of one value per strap workout. It performs no I/O.
package fitness

import (
	"slices"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

const (
	MinAge = 20
	MaxAge = 79

	BodyFreshFor     = 90 * 24 * time.Hour
	ActivityFreshFor = 180 * 24 * time.Hour

	MinNights      = 5
	maxNights      = 7
	nightsLookback = 14 * 24 * time.Hour

	effectSearch = 12 * time.Hour
)

// Cuts are the FRIEND 2022 treadmill percentiles of one age decade in ml/kg/min.
type Cuts struct{ P30, P50, P70, P90 float64 }

// The rows are ages 20-29 to 80-89. The last one only extends the median curve.
var (
	men = [7]Cuts{
		{40.0, 46.5, 51.9, 58.6},
		{33.5, 39.7, 46.4, 55.5},
		{29.7, 35.3, 40.9, 50.8},
		{24.5, 29.2, 34.3, 43.4},
		{20.7, 24.6, 28.7, 37.1},
		{17.3, 20.6, 23.8, 29.4},
		{16.1, 17.6, 20.0, 22.8},
	}
	women = [7]Cuts{
		{30.8, 36.6, 41.8, 49.0},
		{24.2, 28.3, 33.6, 42.1},
		{21.8, 25.7, 30.0, 37.8},
		{20.1, 22.9, 26.3, 32.4},
		{17.0, 19.6, 22.4, 27.3},
		{15.2, 17.2, 19.6, 22.8},
		{13.7, 15.4, 17.3, 20.8},
	}
	activityMETs = map[string]float64{"none": 0, "light": 0.32, "low": 1.06, "mid": 1.76, "high": 3.03}
)

func table(sex string) *[7]Cuts {
	if sex == "male" {
		return &men
	}
	return &women
}

// CutsFor returns the cuts of the age's decade. age must be MinAge to MaxAge.
func CutsFor(age int, sex string) Cuts { return table(sex)[age/10-2] }

// Band returns 0 below P30 to 4 at or above P90. A value on a cut is in the
// upper band.
func (c Cuts) Band(value float64) int {
	band := 0
	for _, cut := range []float64{c.P30, c.P50, c.P70, c.P90} {
		if value >= cut {
			band++
		}
	}
	return band
}

type Point struct{ X, Y float64 }

// Interp is linear between neighbouring points and flat outside them.
func Interp(points []Point, x float64) float64 {
	if x <= points[0].X {
		return points[0].Y
	}
	for i := 1; i < len(points); i++ {
		a, b := points[i-1], points[i]
		if x <= b.X {
			return a.Y + (x-a.X)*(b.Y-a.Y)/(b.X-a.X)
		}
	}
	return points[len(points)-1].Y
}

// MedianVO2 is the median reference at an age, between the decade midpoints.
func MedianVO2(age float64, sex string) float64 {
	rows := table(sex)
	points := make([]Point, len(rows))
	for i, row := range rows {
		points[i] = Point{X: float64(25 + 10*i), Y: row.P50}
	}
	return Interp(points, age)
}

// FitnessAge is the age range whose median reference equals value.
func FitnessAge(value float64, sex string) (low, high int) {
	rows := table(sex)
	points := make([]Point, len(rows))
	for i, row := range rows {
		points[len(rows)-1-i] = Point{X: row.P50, Y: float64(25 + 10*i)}
	}
	centre := min(max(health.RoundHalfUp(Interp(points, value)), 20), 80)
	return max(20, centre-10), min(80, centre+10)
}

// ProfileVO2 is the Jurca NASA model (Am J Prev Med 2005). activity is the
// stored profile answer.
func ProfileVO2(age int, sex string, weightKg, heightCm, restingBPM float64, activity string) float64 {
	bmi := weightKg / (heightCm / 100 * heightCm / 100)
	mets := 18.07 - 0.10*float64(age) - 0.17*bmi - 0.03*restingBPM + activityMETs[activity]
	if sex == "male" {
		mets += 2.77
	}
	return 3.5 * mets
}

// ProfileRange is one standard error either side of the unrounded estimate.
func ProfileRange(value float64) (low, high int) {
	const standardError = 1.45 * 3.5
	return health.RoundHalfUp(value - standardError), health.RoundHalfUp(value + standardError)
}

// Night is one sleeping resting heart rate, dated by its morning.
type Night struct {
	Morning time.Time
	BPM     float64
}

// RecentRestingHR is the median of the latest seven nights in the 14 days up to
// and including the anchor morning, and how many nights it used. It is 0 below
// MinNights.
func RecentRestingHR(anchor time.Time, nights []Night) (bpm float64, used int) {
	recent := make([]Night, 0, len(nights))
	for _, night := range nights {
		if !night.Morning.After(anchor) && anchor.Sub(night.Morning) < nightsLookback {
			recent = append(recent, night)
		}
	}
	slices.SortFunc(recent, func(a, b Night) int { return b.Morning.Compare(a.Morning) })
	recent = recent[:min(len(recent), maxNights)]
	if len(recent) < MinNights {
		return 0, len(recent)
	}
	values := make([]float64, len(recent))
	for i, night := range recent {
		values[i] = night.BPM
	}
	return health.Median(values), len(recent)
}

// Effect is one strap sport effect. VO2 is 0 when the strap gave none.
type Effect struct {
	End time.Time
	VO2 float64
}

// EffectValues gives each workout start the VO2 of its own effect: the
// earliest effect that ends after it and at most 12 hours later. An effect
// belongs to the latest workout started before its end, so it never counts
// twice.
func EffectValues(starts []time.Time, effects []Effect) map[time.Time]float64 {
	matched := make(map[time.Time]Effect, len(starts))
	for _, effect := range effects {
		var owner time.Time
		for _, start := range starts {
			if start.Before(effect.End) && start.After(owner) {
				owner = start
			}
		}
		if owner.IsZero() || effect.End.Sub(owner) > effectSearch {
			continue
		}
		if current, ok := matched[owner]; !ok || effect.End.Before(current.End) {
			matched[owner] = effect
		}
	}
	out := make(map[time.Time]float64, len(matched))
	for start, effect := range matched {
		if effect.VO2 > 0 {
			out[start] = effect.VO2
		}
	}
	return out
}
