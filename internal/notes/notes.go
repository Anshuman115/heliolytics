// Package notes works out the short handwritten lines the app draws beside a
// day's numbers. It reads values the API already serves and does no I/O. A
// slot whose values are missing gets no line.
package notes

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/readiness"
)

const (
	stressMediumFrom = 40
	stressHighFrom   = 80
	hardLoadFrom     = 14
	brokenNightWakes = 3
	weekStepsMinDays = 5
)

// Band is a usual range. A side is nil until enough nights are known.
type Band struct {
	Low, High *float64
}

func (b Band) known() bool { return b.Low != nil && b.High != nil }

func (b Band) holds(value float64) bool { return value >= *b.Low && value <= *b.High }

// Signal is one overnight reading beside its usual range.
type Signal struct {
	Value *float64
	Band  Band
}

type Point struct {
	At    time.Time
	Value float64
}

// Rating is how one sleep score factor did.
type Rating int

const (
	Unrated Rating = iota
	Fine
	HoldingBackALittle
	HoldingBack
)

// WeekSteps is the running week beside the week before it, with the number of
// days of that week that have steps.
type WeekSteps struct {
	Recorded, Elapsed, Steps int
	LastWeek, LastWeekDays   int
}

// WeekAverage is one week of the year trend.
type WeekAverage struct {
	Avg  *float64
	Days int
}

// Input holds a day's served values. Nil, empty and zero mean not known.
type Input struct {
	// Day and Today are IST midnights.
	Day, Today time.Time

	AvgHR, Breath, HRV, Load, Readiness, RestingHR Series
	SleepMins, SleepScore, SpO2Avg                 Series
	Stress, SkinTemp                               Series
	// RecoveryYear is oldest first.
	RecoveryYear             []WeekAverage
	RecoveryAverage          *int
	Workouts                 int
	SleepWakeMins, InBedMins *int
	Week                     *WeekSteps

	// Wakes is nil when the night's stages are missing or cut short.
	Wakes                       *int
	AsleepRating, StayingAsleep Rating
	NapHRDrop                   *float64

	HRVBand   Band
	Overnight []Signal

	SDNNToday           *float64
	SDNNWeek, SDNNMonth Band
	SDNNDays            int

	NightHRV, DayHRV, DayBreath, DaySpO2 []float64

	NightStart, NightEnd time.Time
	NightHRMin           *int
	NightHR              []Point

	BreathingPerHour *float64
	BreathingBand    Band
	BreathingWeek    []*float64

	DistanceM      *float64
	RouteDistanceM float64
	LongSit        bool

	RegularityIndex *int
	OnsetShiftMin   *int

	Steps, StepsGoal, UsualSteps *int

	RecoveryHoursLeft *int
	Recovered         *bool

	// HasSleepPlan is nil when the plan could not be read.
	HasSleepPlan         *bool
	NightsWorn, NightsOf int
	PlanWake             string

	Morning *Morning

	HardRuns   int
	Activities []Activity
}

// Morning compares a night with its plan. Late and Early are nil without a
// planned time.
type Morning struct {
	LateMin, EarlyMin  *int
	AsleepMin, NeedMin int
}

type lines map[string]string

func (l lines) add(slot, text string) {
	if text != "" {
		l[slot] = text
	}
}

// Lines returns the day's line for each slot that has one.
func Lines(in Input) map[string]string {
	out := lines{}
	if in.Day.After(in.Today) {
		return out
	}
	in.today(out)
	in.dayDetails(out)
	in.healthMetrics(out)
	in.sleep(out)
	in.trends(out)
	for _, activity := range in.Activities {
		out.add("workouts.summary."+activity.ID, activity.line())
	}
	return out
}

func (in Input) isToday() bool { return in.Day.Equal(in.Today) }

func (in Input) today(out lines) {
	if score, ok := in.Readiness.today(); ok {
		switch {
		case !in.isToday():
			out.add("today.today", in.Day.Format("Mon 2"))
		case in.Wakes != nil && *in.Wakes >= brokenNightWakes:
			out.add("today.today", fmt.Sprintf("woke %d×", *in.Wakes))
		case readiness.Verdict(int(score)) == readiness.VerdictTrain:
			out.add("today.today", "steady")
		default:
			out.add("today.today", "you today")
		}
	}
	if in.isToday() {
		out.add("today.related-rows", nightHRVLine(in.NightHRV, in.HRVBand))
	} else if _, ok := in.HRV.today(); ok {
		out.add("today.related-rows", in.Day.Format("Mon 2")+" on every screen")
	}
	// This week's gaps count as no steps, so the line never beats the page's own
	// comparison.
	if week := in.Week; week != nil && week.Recorded >= weekStepsMinDays &&
		week.LastWeekDays >= weekStepsMinDays && week.LastWeek > 0 {
		perDay := float64(week.Steps) / float64(week.Elapsed)
		if perDay/(float64(week.LastWeek)/float64(week.LastWeekDays)) >= 1.10 {
			out.add("today.your-week.week-story-page", "a strong week")
		}
	}
}

// nightHRVLine reads the night's five-minute HRV points against the usual band.
func nightHRVLine(points []float64, band Band) string {
	if len(points) < minPoints || !band.known() {
		return ""
	}
	inside, low, high := 0, 0, 0
	for _, point := range points {
		if band.holds(point) {
			inside++
		}
		if point <= *band.Low*0.9 {
			low++
		}
		if point >= *band.High*1.1 {
			high++
		}
	}
	switch {
	case inside*10 >= len(points)*9:
		return "steady all night"
	case low > 0 && low >= high:
		return "dipped low"
	case high > 0:
		return "ran high"
	}
	return ""
}

func (in Input) dayDetails(out lines) {
	off := 0
	for _, signal := range in.Overnight {
		if signal.Value != nil && signal.Band.known() && !signal.Band.holds(*signal.Value) {
			off++
		}
	}
	if off > 0 {
		out.add("day-details.body", words(off)+" off")
	}
	out.add("day-details.day", in.loadLine())
	if stress, ok := in.Stress.today(); ok {
		out.add("day-details.stress", stressLine(stress))
	}
	out.add("day-details.t4-night", brokenNight(in.Wakes))
	if score, ok := in.Readiness.today(); ok {
		switch {
		case readiness.Verdict(int(score)) == readiness.VerdictRest:
			out.add("day-details.t3-recovery", "body is fighting")
		case in.RecoveryAverage != nil && math.Abs(score-float64(*in.RecoveryAverage)) <= 5:
			out.add("day-details.t3-recovery", "holding steady")
		}
	}
}

// loadLine reads the day's load against the 30 days before it.
func (in Input) loadLine() string {
	load, ok := in.Load.today()
	if !ok {
		return ""
	}
	usual := in.Load.before(1).last(monthDays, monthMinDays)
	switch {
	case load >= hardLoadFrom && in.isToday():
		return "a heavy day"
	case load >= hardLoadFrom:
		return "a hard " + in.weekday()
	case len(usual) == 0:
		return ""
	case load > mean(usual) && in.isToday():
		return "a steady push"
	case load > mean(usual):
		return "a steady " + in.weekday()
	case in.isToday():
		return "a light day"
	}
	return "a light " + in.weekday()
}

func (in Input) weekday() string { return strings.ToLower(in.Day.Weekday().String()) }

func stressLine(stress float64) string {
	switch {
	case stress >= stressHighFrom:
		return "ease off"
	case stress >= stressMediumFrom:
		return "stress is up"
	}
	return "calm day"
}

func brokenNight(wakes *int) string {
	if wakes == nil || *wakes < brokenNightWakes {
		return ""
	}
	return fmt.Sprintf("woke %d times", *wakes)
}

func (in Input) healthMetrics(out lines) {
	out.add("health-metrics.breathing-disturbances", in.breathingLine())
	if in.DistanceM != nil && in.RouteDistanceM > 0 && in.RouteDistanceM*2 >= *in.DistanceM {
		out.add("health-metrics.distance", "phone came along")
	}
	out.add("health-metrics.night-vitals", in.settledLine())
	if in.LongSit {
		out.add("health-metrics.on-your-feet", "move a little")
	}
	switch shift := in.OnsetShiftMin; {
	case shift != nil && max(*shift, -*shift) >= 120:
		hours := health.RoundHalfUp(float64(max(*shift, -*shift)) / 60)
		out.add("health-metrics.regularity", fmt.Sprintf("bedtime moved %dh", hours))
	case in.RegularityIndex != nil && health.RegularityBand(*in.RegularityIndex) == health.RegularityRegular:
		out.add("health-metrics.regularity", "steady bedtimes")
	}
	out.add("health-metrics.steps", in.stepsLine())
	if in.Recovered != nil && !*in.Recovered && in.RecoveryHoursLeft != nil && *in.RecoveryHoursLeft >= 6 {
		out.add("health-metrics.time-to-recover.hours-left", "walks are fine")
	}
}

func (in Input) breathingLine() string {
	if in.BreathingPerHour == nil || !in.BreathingBand.known() || *in.BreathingPerHour < *in.BreathingBand.Low {
		return ""
	}
	if in.BreathingBand.holds(*in.BreathingPerHour) {
		return "a quiet night"
	}
	above := 0
	for _, night := range in.BreathingWeek {
		if night != nil && *night > *in.BreathingBand.High {
			above++
		}
	}
	if above > 1 {
		return "a run of them"
	}
	return "just one night"
}

// settledLine tells whether heart rate came near its lowest before the middle
// of the night.
func (in Input) settledLine() string {
	if in.NightHRMin == nil {
		return ""
	}
	middle := in.NightStart.Add(in.NightEnd.Sub(in.NightStart) / 2)
	for _, point := range in.NightHR {
		if point.Value <= float64(*in.NightHRMin+5) {
			if point.At.Before(middle) {
				return "settled early"
			}
			return "settled late"
		}
	}
	return ""
}

func (in Input) stepsLine() string {
	if in.Steps == nil {
		return ""
	}
	steps := float64(*in.Steps)
	if in.StepsGoal != nil && *in.Steps >= *in.StepsGoal {
		if steps >= 1.10*float64(*in.StepsGoal) {
			return "an easy win"
		}
		return "just made it"
	}
	if !in.isToday() || in.UsualSteps == nil || *in.UsualSteps <= 0 {
		return ""
	}
	switch ratio := steps / float64(*in.UsualSteps); {
	case ratio >= 1.10:
		return "ahead of usual"
	case ratio < 0.75:
		return "a short walk helps"
	}
	return ""
}

func (in Input) sleep(out lines) {
	if in.Morning != nil {
		out.add("sleep.morning-summary", in.Morning.line())
	}
	if in.isToday() && in.HasSleepPlan != nil {
		switch {
		case !*in.HasSleepPlan:
			out.add("sleep.wake-buzz", "no plan yet")
		case in.PlanWake != "":
			out.add("sleep.wake-buzz", "plan wake is "+in.PlanWake)
		}
		if *in.HasSleepPlan && in.NightsWorn < in.NightsOf {
			out.add("sleep.sleep-plan", "learning you")
		}
	}
	if in.NapHRDrop != nil {
		text := "a real dip"
		if *in.NapHRDrop < 5 {
			text = "heart rate barely dropped"
		}
		out.add("sleep.adjust-sleep.02-nap-trim", text)
	}
	// A short night without breaks has no agreed line.
	switch {
	case in.AsleepRating == Unrated || in.StayingAsleep == Unrated:
	case in.StayingAsleep == HoldingBack:
		out.add(sleepFactorsSlot, "a broken night")
	case in.StayingAsleep == HoldingBackALittle:
		out.add(sleepFactorsSlot, "a few breaks")
	case in.AsleepRating == Fine && in.Wakes != nil && *in.Wakes < brokenNightWakes:
		out.add(sleepFactorsSlot, "all night, all right")
	}
}

const sleepFactorsSlot = "sleep.what-shaped-the-score.00-time-asleep-staying-asleep-rated"

func (m Morning) line() string {
	switch {
	case m.LateMin != nil && *m.LateMin >= 60:
		return "late night"
	case m.EarlyMin != nil && *m.EarlyMin >= 10:
		return "up early"
	case m.AsleepMin >= m.NeedMin:
		return "plan hit"
	case m.NeedMin-m.AsleepMin <= 60:
		return "a little short"
	}
	return ""
}

var (
	smallWords = [...]string{"zero", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine",
		"ten", "eleven", "twelve", "thirteen", "fourteen", "fifteen", "sixteen", "seventeen", "eighteen", "nineteen"}
	tensWords = [...]string{"", "", "twenty", "thirty", "forty", "fifty", "sixty", "seventy", "eighty", "ninety"}
)

// words spells n from 0 to 99. A larger number stays in digits.
func words(n int) string {
	switch {
	case n < 0 || n > 99:
		return fmt.Sprint(n)
	case n < len(smallWords):
		return smallWords[n]
	case n%10 == 0:
		return tensWords[n/10]
	}
	return tensWords[n/10] + "-" + smallWords[n%10]
}
