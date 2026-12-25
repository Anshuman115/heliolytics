package habitage

import (
	"math"

	"github.com/Anshuman115/heliolytics/internal/health"
)

// Inputs are the six averages of one window. A nil habit is unknown: it adds
// nothing and is not the same as a neutral value.
type Inputs [habitCount]*float64

// Effect is one habit's share of the change in years, after the limits.
type Effect struct {
	Habit    Habit
	Observed *float64
	Typical  float64
	Years    *float64
}

type Score struct {
	Offset  float64
	Low     int
	High    int
	Capped  bool
	Effects [habitCount]Effect
}

func fitnessHabit(h Habit) bool { return h == RestingHR || h == Steps || h == VO2Max }

func terms(in Inputs, age float64, sex string) [habitCount]term {
	var out [habitCount]term
	for habit, value := range in {
		if value == nil {
			continue
		}
		switch Habit(habit) {
		case RestingHR:
			out[habit] = restingTerm(*value, age, sex)
		case Steps:
			out[habit] = stepsTerm(*value, age)
		case VO2Max:
			out[habit] = vo2Term(*value, age, sex)
		case Regularity:
			out[habit] = regularityTerm(*value)
		case Sleep:
			out[habit] = sleepTerm(*value)
		case Strength:
			out[habit] = strengthTerm(*value)
		}
	}
	return out
}

// total applies the shared fitness limit, the shrink factor and the overall limit.
func total(all [habitCount]term, pick func(term) float64) (offset, fitnessRaw float64, limited bool) {
	rest := 0.0
	for habit, t := range all {
		if fitnessHabit(Habit(habit)) {
			fitnessRaw += pick(t)
		} else {
			rest += pick(t)
		}
	}
	sum := shrink * (clamp(fitnessRaw, -yearLimit, yearLimit) + rest)
	return clamp(sum, -yearLimit, yearLimit), fitnessRaw, math.Abs(sum) > yearLimit
}

func score(in Inputs, age int, sex string, early bool) Score {
	years := float64(age)
	all := terms(in, years, sex)
	offset, fitnessRaw, limited := total(all, func(t term) float64 { return t.centre })
	low, _, _ := total(all, func(t term) float64 { return t.low })
	high, _, _ := total(all, func(t term) float64 { return t.high })
	spread := 2.0
	if early {
		spread = 4
	}
	scale := 1.0
	if math.Abs(fitnessRaw) > yearLimit {
		scale = yearLimit / math.Abs(fitnessRaw)
	}
	out := Score{
		Offset: offset,
		Low:    health.RoundHalfUp(min(years+low, years+offset-spread)),
		High:   health.RoundHalfUp(max(years+high, years+offset+spread)),
		Capped: limited || scale < 1,
	}
	for i := range all {
		habit := Habit(i)
		effect := Effect{Habit: habit, Observed: in[i], Typical: typical(habit, years, sex)}
		if in[i] != nil {
			value := shrink * all[i].centre
			if fitnessHabit(habit) {
				value *= scale
			}
			effect.Years = &value
		}
		out.Effects[i] = effect
	}
	return out
}
