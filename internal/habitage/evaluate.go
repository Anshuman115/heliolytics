package habitage

import (
	"math"
	"slices"
	"time"

	"github.com/Anshuman115/heliolytics/internal/fitness"
	"github.com/Anshuman115/heliolytics/internal/health"
)

const (
	// Version names the rules a saved week was computed with. A week saved under
	// another version is computed again.
	Version = 2

	WindowDays     = 180
	minDays        = 30
	blockDays      = 30
	maxBlocks      = 6
	vo2Days        = 90
	minVO2Workouts = 3

	needNights     = 90
	needRegularity = 8

	blockStepDays    = 21
	blockRegularity  = 2
	earlierBlocks    = 3
	paceUnit         = 5.0 / 12
	paceNoiseFloor   = 0.25
	regularityWeeks  = 25
	minRegularPairs  = 7200
	minutesPerDay    = health.MinutesPerDay
	WornBitmapBytes  = minutesPerDay / 8
	historyPadDays   = 8
	day              = 24 * time.Hour
	noonBeforeSunday = 12 * time.Hour
)

// Day holds one IST day. Worn has one bit per minute of the day. Steps is nil
// unless the day is worn long enough, NightLow unless the night qualifies.
type Day struct {
	Start    time.Time
	Worn     []byte
	Steps    *int
	NightLow *float64
}

// MainSleep is one night, dated by its morning.
type MainSleep struct {
	Morning time.Time
	Minutes int
}

// StageSpan is one stretch of a sleep or a nap.
type StageSpan struct {
	From, To time.Time
	Asleep   bool
}

type VO2Workout struct {
	Start time.Time
	Value float64
}

type StrengthWorkout struct {
	Start   time.Time
	Seconds int
}

// History is what one estimate reads. MissingDays are stored days whose Days
// entry is not computed yet.
type History struct {
	MissingDays int

	Days     []Day
	Sleeps   []MainSleep
	Stages   []StageSpan
	VO2      []VO2Workout
	Strength []StrengthWorkout
}

type Person struct {
	Age           *int
	Sex           *string
	NotApplicable bool
}

type Reason string

const (
	NeedsBirthDate Reason = "needs_birth_date"
	AgeOutOfRange  Reason = "age_out_of_range"
	NeedsSex       Reason = "needs_sex"
	NotApplicable  Reason = "not_applicable"
	Preparing      Reason = "preparing"
	Building       Reason = "building"
	FewRestingHR   Reason = "not_enough_resting_hr"
	FewSteps       Reason = "not_enough_steps"
	FewRegularity  Reason = "not_enough_regularity"
	FewSleep       Reason = "not_enough_sleep"
)

type Count struct {
	N  int `json:"n"`
	Of int `json:"of"`
}

type Coverage struct {
	SpanDays      int   `json:"spanDays"`
	RestingHR     Count `json:"restingHr"`
	Steps         Count `json:"steps"`
	Regularity    Count `json:"regularity"`
	Sleep         Count `json:"sleep"`
	VO2Workouts   Count `json:"vo2maxWorkouts"`
	strengthCount int
}

// Evidence grows when more history arrives and does not when a value is only
// corrected.
func (c Coverage) Evidence() int {
	return c.SpanDays + c.RestingHR.N + c.Steps.N + c.Regularity.N + c.Sleep.N + c.VO2Workouts.N + c.strengthCount
}

type Result struct {
	AsOf       time.Time
	NextUpdate time.Time
	Coverage   Coverage
	Early      bool
	Withheld   Reason
	Have, Need *int
	Score      *Score
	Pace       *float64
}

// Sunday is the start of the week's anchor: the most recent Sunday.
func Sunday(t time.Time) time.Time {
	start := health.DayOf(t)
	return start.AddDate(0, 0, -int(start.Weekday()))
}

func Evaluate(asOf time.Time, person Person, history History) Result {
	first := history.firstObservation(asOf.Add(-WindowDays * day))
	span := 0
	if !first.IsZero() {
		span = int((asOf.Sub(first) + day/2) / day)
	}
	days := min(span, WindowDays)
	from := asOf.Add(-time.Duration(days) * day)
	regularity := history.weeklyRegularity(asOf)
	window := history.window(from, asOf, regularity)
	vo2 := history.vo2(asOf)

	out := Result{
		AsOf: asOf, NextUpdate: asOf.AddDate(0, 0, 7), Early: days < WindowDays,
		Coverage: Coverage{
			SpanDays:      days,
			RestingHR:     Count{len(window.lows), share(needNights, days)},
			Steps:         Count{len(window.steps), share(needNights, days)},
			Regularity:    Count{len(window.regularity), max(1, share(needRegularity, days))},
			Sleep:         Count{len(window.sleep), share(needNights, days)},
			VO2Workouts:   Count{len(vo2), minVO2Workouts},
			strengthCount: window.strengthCount,
		},
	}
	if out.withhold(person, history, first) {
		return out
	}

	var median *float64
	if len(vo2) >= minVO2Workouts {
		median = new(health.Median(vo2))
	}
	whole := score(window.inputs(days, median), *person.Age, *person.Sex, out.Early)
	out.Score = &whole
	out.Pace = history.pace(asOf, days, regularity, median, *person.Age, *person.Sex, whole.Offset)
	return out
}

func (r *Result) withhold(person Person, history History, first time.Time) bool {
	c := r.Coverage
	short := func(reason Reason, count Count) bool {
		if count.N >= count.Of {
			return false
		}
		r.Withheld, r.Have, r.Need = reason, &count.N, &count.Of
		return true
	}
	switch {
	case person.Age == nil:
		r.Withheld = NeedsBirthDate
	case *person.Age < fitness.MinAge || *person.Age > fitness.MaxAge:
		r.Withheld = AgeOutOfRange
	case person.Sex == nil:
		r.Withheld = NeedsSex
	case person.NotApplicable:
		r.Withheld = NotApplicable
	case history.MissingDays > 0:
		short(Preparing, Count{len(history.Days), len(history.Days) + history.MissingDays})
	case short(Building, Count{c.SpanDays, minDays}):
		if !first.IsZero() {
			ready := first.Add(minDays*day - day/2)
			for r.NextUpdate.Before(ready) {
				r.NextUpdate = r.NextUpdate.AddDate(0, 0, 7)
			}
		}
	case short(FewRestingHR, c.RestingHR), short(FewSteps, c.Steps),
		short(FewRegularity, c.Regularity), short(FewSleep, c.Sleep):
	default:
		return false
	}
	return true
}

func share(n, days int) int { return (n*days + WindowDays - 1) / WindowDays }

// firstObservation is the first worn minute since from, else the first main
// sleep's morning.
func (h History) firstObservation(from time.Time) time.Time {
	var first time.Time
	for _, d := range h.Days {
		if d.Start.Before(from) || (!first.IsZero() && !d.Start.Before(first)) {
			continue
		}
		for minute := range minutesPerDay {
			if d.worn(minute) {
				first = d.Start.Add(time.Duration(minute) * time.Minute)
				break
			}
		}
	}
	if !first.IsZero() {
		return first
	}
	for _, s := range h.Sleeps {
		if !s.Morning.Before(from) && (first.IsZero() || s.Morning.Before(first)) {
			first = s.Morning
		}
	}
	return first
}

func (d Day) worn(minute int) bool { return d.Worn[minute/8]&(1<<(minute%8)) != 0 }

type window struct {
	lows, steps, sleep, regularity []float64
	strengthSeconds, strengthCount int
}

func (h History) window(from, to time.Time, weeks []weekRegularity) window {
	in := func(at time.Time) bool { return !at.Before(from) && at.Before(to) }
	var out window
	for _, d := range h.Days {
		if !in(d.Start) {
			continue
		}
		if d.NightLow != nil {
			out.lows = append(out.lows, *d.NightLow)
		}
		if d.Steps != nil {
			out.steps = append(out.steps, float64(*d.Steps))
		}
	}
	for _, s := range h.Sleeps {
		if in(s.Morning) {
			out.sleep = append(out.sleep, float64(s.Minutes))
		}
	}
	for _, week := range weeks {
		if in(week.saturday) {
			out.regularity = append(out.regularity, week.index)
		}
	}
	for _, s := range h.Strength {
		if in(s.Start) {
			out.strengthSeconds += s.Seconds
			out.strengthCount++
		}
	}
	return out
}

func (w window) inputs(days int, vo2 *float64) Inputs {
	return Inputs{
		RestingHR:  new(health.Median(w.lows)),
		Steps:      new(mean(w.steps)),
		VO2Max:     vo2,
		Regularity: new(mean(w.regularity)),
		Sleep:      new(mean(w.sleep)),
		Strength:   new(float64(w.strengthSeconds) / 60 * 7 / float64(days)),
	}
}

func mean(values []float64) float64 {
	sum := 0.0
	for _, v := range values {
		sum += v
	}
	return sum / float64(len(values))
}

func (h History) vo2(asOf time.Time) []float64 {
	var out []float64
	for _, w := range h.VO2 {
		if w.Value > 0 && !w.Start.Before(asOf.Add(-vo2Days*day)) && w.Start.Before(asOf) {
			out = append(out, w.Value)
		}
	}
	return out
}

func (h History) pace(asOf time.Time, days int, weeks []weekRegularity, vo2 *float64,
	age int, sex string, whole float64) *float64 {
	var recent *float64
	var earlier []float64
	for block := range min(days/blockDays, maxBlocks) {
		to := asOf.Add(-time.Duration(block*blockDays) * day)
		w := h.window(to.Add(-blockDays*day), to, weeks)
		if len(w.steps) < blockStepDays || len(w.regularity) < blockRegularity || len(w.lows) == 0 || len(w.sleep) == 0 {
			if block == 0 {
				return nil
			}
			continue
		}
		offset := score(w.inputs(blockDays, vo2), age, sex, false).Offset
		if block == 0 {
			recent = &offset
		} else {
			earlier = append(earlier, offset)
		}
	}
	if recent == nil || len(earlier) < earlierBlocks {
		return nil
	}
	return new(paceOf(*recent, whole, earlier))
}

// paceOf reports a change only when it is outside the spread of the earlier blocks.
func paceOf(recent, whole float64, earlier []float64) float64 {
	average, squares := mean(earlier), 0.0
	for _, offset := range earlier {
		squares += (offset - average) * (offset - average)
	}
	deviation := math.Sqrt(squares / float64(len(earlier)-1))
	delta := recent - whole
	if math.Abs(delta) < max(2*deviation, paceNoiseFloor) {
		return 1
	}
	return float64(health.RoundHalfUp(2*clamp(1+delta/paceUnit, -1, 3))) / 2
}

type weekRegularity struct {
	saturday time.Time
	index    float64
}

const (
	stateUnknown = iota
	stateAwake
	stateAsleep
)

// weeklyRegularity compares each minute with the same minute a day later over
// the week that ends at each Saturday noon before asOf, newest first. A noon to
// noon day without any recorded sleep is unknown, not awake.
func (h History) weeklyRegularity(asOf time.Time) []weekRegularity {
	origin := asOf.Add(-(WindowDays + historyPadDays) * day)
	states := make([]uint8, (WindowDays+historyPadDays)*minutesPerDay)
	for _, d := range h.Days {
		base := int(d.Start.Sub(origin) / time.Minute)
		if base < 0 || base+minutesPerDay > len(states) {
			continue
		}
		for minute := range minutesPerDay {
			if d.worn(minute) {
				states[base+minute] = stateAwake
			}
		}
	}
	overlay := func(asleep bool, state uint8) {
		for _, span := range h.Stages {
			if span.Asleep != asleep || !span.To.After(span.From) {
				continue
			}
			first := int(math.Floor(span.From.Sub(origin).Minutes()))
			last := int(math.Ceil(span.To.Sub(origin).Minutes()))
			for minute := max(first, 0); minute < min(last, len(states)); minute++ {
				states[minute] = state
			}
		}
	}
	overlay(false, stateAwake)
	overlay(true, stateAsleep)
	for noon := minutesPerDay / 2; noon+minutesPerDay <= len(states); noon += minutesPerDay {
		if day := states[noon : noon+minutesPerDay]; !slices.Contains(day, stateAsleep) {
			clear(day)
		}
	}

	var out []weekRegularity
	end := len(states) - int(noonBeforeSunday/time.Minute)
	for week := range regularityWeeks {
		last := end - (7*week+1)*minutesPerDay
		first := last - 7*minutesPerDay
		if first < 0 {
			break
		}
		valid, matches := 0, 0
		for minute := first; minute < last; minute++ {
			a, b := states[minute], states[minute+minutesPerDay]
			if a == stateUnknown || b == stateUnknown {
				continue
			}
			valid++
			if a == b {
				matches++
			}
		}
		if valid >= minRegularPairs {
			out = append(out, weekRegularity{
				saturday: asOf.AddDate(0, 0, -1-7*week),
				index:    -100 + 200*float64(matches)/float64(valid),
			})
		}
	}
	return out
}
