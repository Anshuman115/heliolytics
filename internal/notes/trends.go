package notes

import (
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/Anshuman115/heliolytics/internal/readiness"
)

const shortNightMins = 420

func (in Input) trends(out lines) {
	in.trendDay(out)
	in.trendWeek(out)
	in.trendMonth(out)
	in.trendHalfYear(out)
	in.trendYear(out)
}

func (in Input) trendDay(out lines) {
	if bpm, ok := in.AvgHR.today(); ok {
		out.add("trends.trends-avg-hr.day", fmt.Sprintf("%.0f bpm across the day", math.Round(bpm)))
	}
	if len(in.DayBreath) >= minPoints {
		out.add("trends.trends-breath.day", pick(span(in.DayBreath) <= 4, "even all night", "breath swung"))
	}
	if in.Workouts > 0 {
		out.add("trends.trends-calories.day", plural(in.Workouts, "session")+" logged")
	}
	sleptThrough := ""
	if in.Wakes != nil && *in.Wakes == 0 {
		sleptThrough = "slept through"
	}
	if in.SleepWakeMins != nil && in.InBedMins != nil && *in.InBedMins > 0 {
		pct := int(math.Round(float64(*in.SleepWakeMins) * 100 / float64(*in.InBedMins)))
		out.add("trends.trends-efficiency.day", pick(pct == 0, sleptThrough, words(pct)+" percent awake"))
	}
	if in.SleepWakeMins != nil {
		out.add("trends.trends-in-bed.day",
			pick(*in.SleepWakeMins == 0, sleptThrough, fmt.Sprintf("%dm awake", *in.SleepWakeMins)))
	}
	if half := len(in.DayHRV) / 2; len(in.DayHRV) >= minPoints {
		change := tidy(mean(in.DayHRV[len(in.DayHRV)-half:]) - mean(in.DayHRV[:half]))
		out.add("trends.trends-hrv.day", drift(change, -3, 3, "easing down", "steady at rest", "rising at rest"))
	}
	if in.HardRuns > 0 {
		out.add("trends.trends-load.day", plural(in.HardRuns, "hard run"))
	}
	if today, ok := in.RestingHR.today(); ok {
		if usual := in.RestingHR.last(monthDays, monthMinDays); usual != nil {
			switch diff := tidy(today - mean(usual)); {
			case diff <= -2:
				out.add("trends.trends-rhr.day", "lower than usual")
			case diff >= 2:
				out.add("trends.trends-rhr.day", "higher than usual")
			default:
				out.add("trends.trends-rhr.day", "right at usual")
			}
		}
	}
	out.add("trends.trends-sleep.day", brokenNight(in.Wakes))
	if in.Wakes != nil {
		switch *in.Wakes {
		case 0:
			out.add("trends.trends-sleep-hrs.day", "slept through")
		case 1:
			out.add("trends.trends-sleep-hrs.day", "woke once")
		case 2:
			out.add("trends.trends-sleep-hrs.day", "woke twice")
		default:
			out.add("trends.trends-sleep-hrs.day", brokenNight(in.Wakes))
		}
	}
	out.add("trends.trends-spo2.day", in.oxygenDay())
	if stress, ok := in.Stress.today(); ok {
		out.add("trends.trends-stress.day", stressLine(stress))
	}
}

// oxygenDay names one dip only when a single reading was low. Several readings
// from 90 to 94 have no agreed line.
func (in Input) oxygenDay() string {
	if len(in.DaySpO2) == 0 {
		return ""
	}
	low := slices.Min(in.DaySpO2)
	below := func(limit float64) int {
		return count(in.DaySpO2, func(v float64) bool { return v < limit })
	}
	switch {
	case low >= 95:
		return "all night in range"
	case low >= 90 && below(95) == 1:
		return "one dip below 95"
	case low >= 90:
		return ""
	case below(90) == 1:
		return "one dip below 90"
	}
	return "dips below 90"
}

func (in Input) trendWeek(out lines) {
	if breath := in.Breath.last(weekDays, weekMinDays); breath != nil {
		out.add("trends.trends-breath.w", pick(span(breath) <= 3, "steady nights", "breath shifting"))
	}
	if today, ok := in.HRV.today(); ok && in.HRVBand.known() && in.HRV.last(weekDays, weekMinDays) != nil {
		out.add("trends.trends-hrv.w", bandLine(today, in.HRVBand, "below baseline", "above baseline"))
	}
	if in.SDNNToday != nil && in.SDNNWeek.known() {
		out.add("trends.trends-hrv-sdnn.w", bandLine(*in.SDNNToday, in.SDNNWeek, "below your band", "above your band"))
	}
	if scores := in.Readiness.last(weekDays, weekMinDays); scores != nil {
		off := count(scores, func(v float64) bool { return !good(v) })
		switch off {
		case 0:
			out.add("trends.trends-recovery.w", "all in range")
		case 1:
			out.add("trends.trends-recovery.w", "one day off normal")
		default:
			out.add("trends.trends-recovery.w", fmt.Sprintf("%d days off normal", off))
		}
	}
	week, month := in.RestingHR.last(weekDays, weekMinDays), in.RestingHR.last(monthDays, monthMinDays)
	if week != nil && month != nil {
		switch diff := tidy(mean(week) - mean(month)); {
		case diff > 1:
			out.add("trends.trends-rhr.w", "running warm")
		case diff < -1:
			out.add("trends.trends-rhr.w", "easing down")
		default:
			out.add("trends.trends-rhr.w", "settled")
		}
	}
	switch short := count(in.SleepMins.last(weekDays, weekMinDays), shortNight); {
	case short > 2:
		out.add("trends.trends-sleep.w", fmt.Sprintf("%d short nights", short))
	case short > 0:
		out.add("trends.trends-sleep.w", plural(short, "short night"))
	}
	if days := in.SpO2Avg.last(weekDays, weekMinDays); days != nil {
		// Several days from 90 to 94 have no agreed line.
		switch {
		case count(days, oxygenBelow(90)) > 0:
			out.add("trends.trends-spo2.w", "dips below 90")
		case count(days, oxygenBelow(95)) == 0:
			out.add("trends.trends-spo2.w", "all in range")
		case count(days, oxygenBelow(95)) == 1:
			out.add("trends.trends-spo2.w", "a dip this week")
		}
	}
	if stress := in.Stress.last(weekDays, weekMinDays); stress != nil {
		calm := count(stress, below(stressMediumFrom))
		switch {
		case count(stress, below(stressHighFrom)) < len(stress):
			out.add("trends.trends-stress.w", "a tense week")
		case calm >= 5:
			out.add("trends.trends-stress.w", "calm week")
		case calm < len(stress):
			out.add("trends.trends-stress.w", "some stress")
		}
	}
}

func (in Input) trendMonth(out lines) {
	if breath := in.Breath.last(monthDays, monthMinDays); breath != nil {
		out.add("trends.trends-breath.m", pick(span(breath) <= 3.5, "even breathing", "breath shifting"))
	}
	if today, ok := in.HRV.today(); ok {
		if usual := in.HRV.last(monthDays, monthMinDays); usual != nil {
			out.add("trends.trends-hrv.m",
				climb(tidy(today-mean(usual)), 3, "drifting down", "holding steady", "trending up"))
		}
	}
	if in.SDNNToday != nil && in.SDNNMonth.known() && in.SDNNDays >= monthMinDays {
		out.add("trends.trends-hrv-sdnn.m", bandLine(*in.SDNNToday, in.SDNNMonth, "below your band", "above your band"))
	}
	if loads := in.Load.last(monthDays, monthMinDays); loads != nil {
		usual := mean(loads)
		if big := count(loads, func(v float64) bool { return v > 1.5*usual }); big > 0 {
			out.add("trends.trends-load.m", plural(big, "big day"))
		}
	}
	switch days := count(in.Readiness.last(monthDays, monthMinDays), good); {
	case days == 1:
		out.add("trends.trends-recovery.m", "one good day")
	case days > 1:
		out.add("trends.trends-recovery.m", fmt.Sprintf("%d good days", days))
	}
	if today, ok := in.RestingHR.today(); ok {
		if usual := in.RestingHR.last(monthDays, monthMinDays); usual != nil {
			switch beats := int(math.Round(tidy(mean(usual) - today))); {
			case beats > 0:
				out.add("trends.trends-rhr.m", plural(beats, "beat")+" down")
			case beats < 0:
				out.add("trends.trends-rhr.m", plural(-beats, "beat")+" up")
			default:
				out.add("trends.trends-rhr.m", "right at usual")
			}
		}
	}
	if scores := in.SleepScore.last(monthDays, monthMinDays); scores != nil {
		short := count(in.SleepMins.last(monthDays, 0), shortNight)
		out.add("trends.trends-sleep.m", pick(mean(scores) >= 80 && short <= 4, "solid month", "patchy month"))
	}
	if in.SleepMins.last(monthDays, monthMinDays) != nil {
		out.add("trends.trends-sleep-hrs.m", in.shortWeekday())
	}
	if days := in.SpO2Avg.last(monthDays, monthMinDays); days != nil {
		switch {
		case count(days, oxygenBelow(90)) > 0:
			out.add("trends.trends-spo2.m", "oxygen dipped")
		case math.Round(mean(days)*10)/10 < 95:
			out.add("trends.trends-spo2.m", "oxygen low")
		default:
			out.add("trends.trends-spo2.m", "steady oxygen")
		}
	}
	if stress := in.Stress.last(monthDays, monthMinDays); stress != nil {
		// 20 and 15 of 30 days, kept as shares because a month can have gaps.
		calm := count(stress, below(stressMediumFrom))
		switch {
		case calm*3 >= len(stress)*2:
			out.add("trends.trends-stress.m", "mostly low")
		case calm*2 >= len(stress):
			out.add("trends.trends-stress.m", "mixed month")
		default:
			out.add("trends.trends-stress.m", "stress is up")
		}
	}
	if temp := in.SkinTemp.last(monthDays, monthMinDays); temp != nil {
		out.add("trends.trends-temp.m",
			drift(tidy(mean(temp)), -0.2, 0.2, "a cool month", "steady all month", "a warm month"))
	}
}

// shortWeekday names the weekday with the most short nights, three at least. A
// Friday wins a tie.
func (in Input) shortWeekday() string {
	var short [7]int
	for back := range min(monthDays, len(in.SleepMins)) {
		if mins := in.SleepMins[len(in.SleepMins)-1-back]; mins != nil && shortNight(*mins) {
			short[in.Day.AddDate(0, 0, -back).Weekday()]++
		}
	}
	worst := time.Friday
	for day, nights := range short {
		if nights > short[worst] {
			worst = time.Weekday(day)
		}
	}
	if short[worst] < 3 {
		return "no short pattern"
	}
	return "short " + worst.String() + "s"
}

func (in Input) trendHalfYear(out lines) {
	if change, ok := in.Breath.shift(); ok {
		out.add("trends.trends-breath.6m", drift(change, -0.5, 0.5, "breath easing", "stable", "breath rising"))
	}
	if change, ok := in.HRV.shift(); ok {
		out.add("trends.trends-hrv.6m", climb(change, 2, "slow fade", "holding steady", "slow rise"))
	}
	if change, ok := in.Readiness.shift(); ok {
		out.add("trends.trends-recovery.6m",
			pick(change > 12, "a steep climb", climb(change, 3, "a slow dip", "holding steady", "a steady climb")))
	}
	if change, ok := in.RestingHR.shift(); ok {
		out.add("trends.trends-rhr.6m", climb(change, 1, "drifting down", "holding steady", "creeping up"))
	}
	if change, ok := in.SleepScore.shift(); ok {
		out.add("trends.trends-sleep.6m",
			drift(change, -3, 3, "sleep is slipping", "sleep is steady", "sleep is climbing"))
	}
	if _, ok := in.SpO2Avg.shift(); ok {
		switch dips := count(in.SpO2Avg.last(halfYearDays, 0), oxygenBelow(90)); dips {
		case 0:
			out.add("trends.trends-spo2.6m", "no dips")
		case 1:
			out.add("trends.trends-spo2.6m", "one dip below 90")
		default:
			out.add("trends.trends-spo2.6m", fmt.Sprintf("%d dips below 90", dips))
		}
	}
	if change, ok := in.Stress.shift(); ok {
		out.add("trends.trends-stress.6m", climb(change, 3, "calmer lately", "holding steady", "stress is rising"))
	}
}

func (in Input) trendYear(out lines) {
	if len(in.RecoveryYear) < 2*yearPart {
		return
	}
	first, ok := weeksMean(in.RecoveryYear[:yearPart])
	if !ok {
		return
	}
	last, ok := weeksMean(in.RecoveryYear[len(in.RecoveryYear)-yearPart:])
	if !ok {
		return
	}
	out.add("trends.trends-recovery.y",
		drift(tidy(last-first), -5, 5, "a fading year", "a steady year", "a rising year"))
}

func weeksMean(weeks []WeekAverage) (float64, bool) {
	var averages []float64
	days := 0
	for _, week := range weeks {
		if week.Avg != nil {
			averages = append(averages, *week.Avg)
			days += week.Days
		}
	}
	if days < partMinDays {
		return 0, false
	}
	return mean(averages), true
}

func good(score float64) bool { return readiness.Band(int(score)) == readiness.BandGood }

func shortNight(mins float64) bool { return mins < shortNightMins }

func below(limit float64) func(float64) bool {
	return func(v float64) bool { return v < limit }
}

// oxygenBelow compares a daily average in whole percent, as the page shows it.
func oxygenBelow(limit float64) func(float64) bool {
	return func(v float64) bool { return math.Round(v) < limit }
}

func pick(first bool, yes, no string) string {
	if first {
		return yes
	}
	return no
}

// drift needs a change past a limit. A change on the limit is steady.
func drift(change, low, high float64, down, steady, up string) string {
	switch {
	case change < low:
		return down
	case change > high:
		return up
	}
	return steady
}

// climb needs a change of at least limit either way.
func climb(change, limit float64, down, steady, up string) string {
	switch {
	case change <= -limit:
		return down
	case change >= limit:
		return up
	}
	return steady
}

func bandLine(value float64, band Band, low, high string) string {
	switch {
	case value < *band.Low:
		return low
	case value > *band.High:
		return high
	}
	return "in your range"
}

func plural(n int, noun string) string {
	if n != 1 {
		noun += "s"
	}
	return words(n) + " " + noun
}
