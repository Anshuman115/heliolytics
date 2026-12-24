// Package habitage computes the weekly Habit Age estimate. It performs no I/O.
// The limits, curves and weights are the owner's model; it is an estimate and
// not a medical age.
package habitage

import (
	"math"

	"github.com/Anshuman115/heliolytics/internal/fitness"
)

type Habit int

const (
	RestingHR Habit = iota
	Steps
	VO2Max
	Regularity
	Sleep
	Strength
	habitCount
)

const (
	yearSlope = 0.09165
	shrink    = 0.6
	yearLimit = 5.0

	seatedOffset    = 10.0
	youngSteps      = 7803.0
	oldSteps        = 5649.0
	regularityPoint = 80.9
	sleepPoint      = 420.0
)

// term is one habit's effect in model years, before the shared limits.
type term struct{ centre, low, high float64 }

type points = []fitness.Point

func years(ratio float64) float64 { return math.Log(ratio) / yearSlope }

func inYears(ratios points) points {
	out := make(points, len(ratios))
	for i, p := range ratios {
		out[i] = fitness.Point{X: p.X, Y: years(p.Y)}
	}
	return out
}

var (
	seatedMen   = points{{X: 30, Y: 69}, {X: 50, Y: 68}, {X: 70, Y: 67}}
	seatedWomen = points{{X: 30, Y: 74}, {X: 50, Y: 71}, {X: 70, Y: 70}}

	stepsYoung = inYears(points{{X: 3000, Y: 1.12}, {X: 4000, Y: 0.89}, {X: 5000, Y: 0.71}, {X: 6000, Y: 0.56},
		{X: 7000, Y: 0.46}, {X: 8000, Y: 0.40}, {X: 9000, Y: 0.38}, {X: 10000, Y: 0.38}})
	stepsOld = inYears(points{{X: 3000, Y: 1.12}, {X: 4000, Y: 0.89}, {X: 5000, Y: 0.71}, {X: 6000, Y: 0.61},
		{X: 7000, Y: 0.56}, {X: 8000, Y: 0.54}, {X: 9000, Y: 0.52}, {X: 10000, Y: 0.50},
		{X: 12000, Y: 0.47}, {X: 14000, Y: 0.44}, {X: 16000, Y: 0.41}})

	regularityYears = points{{X: 68.2, Y: 2.71}, {X: 75.1, Y: 0.68}, {X: regularityPoint, Y: 0}, {X: 85.2, Y: -0.43}, {X: 89.4, Y: -0.57}}

	sleepYears = inYears(points{{X: 270, Y: 1.44}, {X: 300, Y: 1.29}, {X: 330, Y: 1.16}, {X: 360, Y: 1.06}, {X: 390, Y: 1.01}, {X: sleepPoint, Y: 1}})

	strengthCentre = points{{X: 0, Y: 1}, {X: 15, Y: 0.95}, {X: 45, Y: 0.91}, {X: 75, Y: 0.91}, {X: 105, Y: 0.87}, {X: 135, Y: 0.92}}
	strengthLow    = points{{X: 0, Y: 1}, {X: 15, Y: 0.92}, {X: 45, Y: 0.87}, {X: 75, Y: 0.86}, {X: 105, Y: 0.81}, {X: 135, Y: 0.86}}
	strengthHigh   = points{{X: 0, Y: 1}, {X: 15, Y: 0.97}, {X: 45, Y: 0.95}, {X: 75, Y: 0.96}, {X: 105, Y: 0.95}, {X: 135, Y: 0.98}}
)

func clamp(x, low, high float64) float64 { return min(max(x, low), high) }

func newTerm(centre, a, b, low, high float64) term {
	return term{
		centre: clamp(centre, low, high),
		low:    clamp(min(a, b), low, high),
		high:   clamp(max(a, b), low, high),
	}
}

func halfBand(centre, low, high float64) term {
	c := clamp(centre, low, high)
	return newTerm(c, 0.5*c, 1.5*c, low, high)
}

func seatedReference(age float64, sex string) float64 {
	if sex == "male" {
		return fitness.Interp(seatedMen, age)
	}
	return fitness.Interp(seatedWomen, age)
}

func restingTerm(sleepingBPM, age float64, sex string) term {
	d := max(sleepingBPM+seatedOffset, 45) - seatedReference(age, sex)
	at := func(ratio float64) float64 { return d * years(ratio) / 10 }
	return newTerm(at(1.17), at(1.14), at(1.19), -4, 4)
}

func olderShare(age float64) float64 { return clamp((age-55)/10, 0, 1) }

func stepsTerm(steps, age float64) term {
	young := clamp(fitness.Interp(stepsYoung, steps)-fitness.Interp(stepsYoung, youngSteps), -1.5, 1.5)
	old := clamp(fitness.Interp(stepsOld, steps)-fitness.Interp(stepsOld, oldSteps), -2, 2)
	w := olderShare(age)
	limit := (1-w)*1.5 + w*2
	return halfBand((1-w)*young+w*old, -limit, limit)
}

func regularityTerm(index float64) term {
	return halfBand(fitness.Interp(regularityYears, index), -0.57, 2.71)
}

func sleepTerm(minutes float64) term {
	return halfBand(fitness.Interp(sleepYears, minutes), 0, 4)
}

func strengthTerm(minutesPerWeek float64) term {
	return newTerm(
		years(fitness.Interp(strengthCentre, minutesPerWeek)),
		years(fitness.Interp(strengthLow, minutesPerWeek)),
		years(min(1, fitness.Interp(strengthHigh, minutesPerWeek))),
		-1.52, 0)
}

func vo2Term(value, age float64, sex string) term {
	mets := (value - fitness.MedianVO2(age, sex)) / 3.5
	at := func(ratio float64) float64 { return 0.5 * years(ratio) * mets }
	return newTerm(at(0.87), at(0.84), at(0.90), -2, 2)
}

func typical(habit Habit, age float64, sex string) float64 {
	switch habit {
	case RestingHR:
		return seatedReference(age, sex) - seatedOffset
	case Steps:
		w := olderShare(age)
		return (1-w)*youngSteps + w*oldSteps
	case VO2Max:
		return fitness.MedianVO2(age, sex)
	case Regularity:
		return regularityPoint
	case Sleep:
		return sleepPoint
	default:
		return 0
	}
}
