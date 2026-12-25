package notes

import "testing"

type field func(*Input) *Series

var (
	breath    field = func(in *Input) *Series { return &in.Breath }
	hrv       field = func(in *Input) *Series { return &in.HRV }
	load      field = func(in *Input) *Series { return &in.Load }
	recovery  field = func(in *Input) *Series { return &in.Readiness }
	resting   field = func(in *Input) *Series { return &in.RestingHR }
	asleep    field = func(in *Input) *Series { return &in.SleepMins }
	sleep     field = func(in *Input) *Series { return &in.SleepScore }
	oxygenAvg field = func(in *Input) *Series { return &in.SpO2Avg }
	oxygenLow field = func(in *Input) *Series { return &in.SpO2Min }
	stress    field = func(in *Input) *Series { return &in.Stress }
	temp      field = func(in *Input) *Series { return &in.SkinTemp }
)

func (f field) is(parts ...Series) func(*Input) {
	return func(in *Input) { *f(in) = join(parts...) }
}

func both(sets ...func(*Input)) func(*Input) {
	return func(in *Input) {
		for _, set := range sets {
			set(in)
		}
	}
}

func TestTrendDayLines(t *testing.T) {
	spo2 := func(low float64, readings ...float64) func(*Input) {
		return both(oxygenLow.is(flat(1, low)), func(in *Input) { in.DaySpO2 = readings })
	}
	dayHRV := func(first, second float64) func(*Input) {
		return func(in *Input) { in.DayHRV = append(values(6, first), values(6, second)...) }
	}
	dayBreath := func(low, high float64) func(*Input) {
		return func(in *Input) { in.DayBreath = append(values(11, low), high) }
	}
	awake := func(wake, bed int) func(*Input) {
		return func(in *Input) { in.SleepWakeMins, in.InBedMins = &wake, &bed }
	}
	wakes := func(n int) func(*Input) { return func(in *Input) { in.Wakes = &n } }
	did := func(n int) func(*Input) { return func(in *Input) { in.Workouts, in.HardRuns = n, n } }
	const avg, hrvDay, breathDay = "trends.trends-avg-hr.day", "trends.trends-hrv.day", "trends.trends-breath.day"
	const efficiency, bed, hours = "trends.trends-efficiency.day", "trends.trends-in-bed.day", "trends.trends-sleep-hrs.day"
	const calories, hard, rhr = "trends.trends-calories.day", "trends.trends-load.day", "trends.trends-rhr.day"
	const oxygen, broken = "trends.trends-spo2.day", "trends.trends-sleep.day"
	check(t, []rule{
		{"rounded", func(in *Input) { in.AvgHR = flat(1, 67.5) }, avg, "68 bpm across the day"},
		{"no average", func(in *Input) { in.AvgHR = gap(1) }, avg, ""},
		{"even", dayBreath(12, 16), breathDay, "even all night"},
		{"swung", dayBreath(12, 16.1), breathDay, "breath swung"},
		{"few readings", func(in *Input) { in.DayBreath = values(11, 14) }, breathDay, ""},
		{"none", did(0), calories, ""},
		{"one", did(1), calories, "one session logged"},
		{"two", did(2), calories, "two sessions logged"},
		{"none", did(0), hard, ""},
		{"one", did(1), hard, "one hard run"},
		{"two", did(2), hard, "two hard runs"},
		{"percent", awake(25, 480), efficiency, "five percent awake"},
		{"zero percent without wakes", both(awake(1, 480), wakes(0)), efficiency, "slept through"},
		{"zero percent with a wake", both(awake(1, 480), wakes(1)), efficiency, ""},
		{"zero percent, wakes unknown", awake(1, 480), efficiency, ""},
		{"no bed time", awake(25, 0), efficiency, ""},
		{"minutes", awake(25, 480), bed, "25m awake"},
		{"no minutes awake", both(awake(0, 480), wakes(0)), bed, "slept through"},
		{"no minutes but a wake", both(awake(0, 480), wakes(1)), bed, ""},
		{"no sleep", func(*Input) {}, bed, ""},
		{"rising", dayHRV(40, 43.1), hrvDay, "rising at rest"},
		{"three is steady", dayHRV(40, 43), hrvDay, "steady at rest"},
		{"easing", dayHRV(43.1, 40), hrvDay, "easing down"},
		{"few points", func(in *Input) { in.DayHRV = values(11, 40) }, hrvDay, ""},
		{"lower", resting.is(flat(29, 60), flat(1, 57.9)), rhr, "lower than usual"},
		{"higher", resting.is(flat(29, 60), flat(1, 62.1)), rhr, "higher than usual"},
		{"usual", resting.is(flat(29, 60), flat(1, 61.9)), rhr, "right at usual"},
		{"nineteen days", resting.is(flat(19, 60)), rhr, ""},
		{"zero", wakes(0), hours, "slept through"},
		{"once", wakes(1), hours, "woke once"},
		{"twice", wakes(2), hours, "woke twice"},
		{"more", wakes(5), hours, "woke 5 times"},
		{"twice is not broken", wakes(2), broken, ""},
		{"three is broken", wakes(3), broken, "woke 3 times"},
		{"in range", spo2(95, 95, 97), oxygen, "all night in range"},
		{"one low reading", spo2(94, 94, 97), oxygen, "one dip below 95"},
		{"several low readings", spo2(90, 94, 90), oxygen, ""},
		{"one very low reading", spo2(89, 89, 94), oxygen, "one dip below 90"},
		{"several very low", spo2(88, 88, 89), oxygen, "dips below 90"},
		{"no minimum", func(*Input) {}, oxygen, ""},
	})
}

func TestTrendWeekLines(t *testing.T) {
	inBand := func(today float64) func(*Input) {
		return both(hrv.is(flat(7, today)), func(in *Input) { in.HRVBand = band(40, 50) })
	}
	sdnn := func(today float64) func(*Input) {
		return func(in *Input) { in.SDNNToday, in.SDNNWeek = &today, band(40, 50) }
	}
	const breathW, hrvW, sdnnW, recoveryW = "trends.trends-breath.w", "trends.trends-hrv.w", "trends.trends-hrv-sdnn.w", "trends.trends-recovery.w"
	const rhrW, sleepW, oxygenW, stressW = "trends.trends-rhr.w", "trends.trends-sleep.w", "trends.trends-spo2.w", "trends.trends-stress.w"
	check(t, []rule{
		{"steady", breath.is(flat(6, 13), flat(1, 16)), breathW, "steady nights"},
		{"shifting", breath.is(flat(6, 13), flat(1, 16.1)), breathW, "breath shifting"},
		{"four days", breath.is(gap(3), flat(4, 13)), breathW, "steady nights"},
		{"three days", breath.is(gap(4), flat(3, 13)), breathW, ""},
		{"above", inBand(50.1), hrvW, "above baseline"},
		{"edge", inBand(50), hrvW, "in your range"},
		{"below", inBand(39.9), hrvW, "below baseline"},
		{"no range", hrv.is(flat(7, 45)), hrvW, ""},
		{"three days", both(hrv.is(flat(3, 45)), func(in *Input) { in.HRVBand = band(40, 50) }), hrvW, ""},
		{"above", sdnn(51), sdnnW, "above your band"},
		{"inside", sdnn(40), sdnnW, "in your range"},
		{"below", sdnn(39), sdnnW, "below your band"},
		{"no reading", func(in *Input) { in.SDNNWeek = band(1, 2) }, sdnnW, ""},
		{"all good", recovery.is(flat(7, 75)), recoveryW, "all in range"},
		{"one off", recovery.is(flat(6, 75), flat(1, 74)), recoveryW, "one day off normal"},
		{"three off", recovery.is(flat(4, 75), flat(3, 74)), recoveryW, "3 days off normal"},
		{"three scores", recovery.is(flat(3, 75)), recoveryW, ""},
		{"settled", resting.is(flat(23, 60), flat(7, 61.3)), rhrW, "settled"},
		{"warm", resting.is(flat(23, 60), flat(7, 61.4)), rhrW, "running warm"},
		{"easing", resting.is(flat(23, 60), flat(7, 58.6)), rhrW, "easing down"},
		{"short month", resting.is(flat(19, 60)), rhrW, ""},
		{"none short", asleep.is(flat(7, 420)), sleepW, ""},
		{"one short", asleep.is(flat(6, 420), flat(1, 419)), sleepW, "one short night"},
		{"two short", asleep.is(flat(5, 420), flat(2, 419)), sleepW, "two short nights"},
		{"three short", asleep.is(flat(4, 420), flat(3, 419)), sleepW, "3 short nights"},
		{"three nights", asleep.is(flat(3, 100)), sleepW, ""},
		{"in range", oxygenLow.is(flat(7, 95)), oxygenW, "all in range"},
		{"one dip", oxygenLow.is(flat(6, 95), flat(1, 90)), oxygenW, "a dip this week"},
		{"several dips", oxygenLow.is(flat(5, 95), flat(2, 94)), oxygenW, ""},
		{"below ninety", oxygenLow.is(flat(5, 95), flat(1, 94), flat(1, 89)), oxygenW, "dips below 90"},
		{"calm", stress.is(flat(5, 39), flat(2, 40)), stressW, "calm week"},
		{"some", stress.is(flat(4, 39), flat(3, 40)), stressW, "some stress"},
		{"tense", stress.is(flat(6, 39), flat(1, 80)), stressW, "a tense week"},
		{"four calm days", stress.is(flat(4, 39)), stressW, ""},
	})
}

func TestTrendMonthLines(t *testing.T) {
	sdnn := func(days int) func(*Input) {
		return func(in *Input) { in.SDNNToday, in.SDNNMonth, in.SDNNDays = new(51.0), band(40, 50), days }
	}
	// friday is the last day, so index 29-7k is a Friday and 28-7k a Thursday.
	shortOn := func(nights ...int) func(*Input) {
		return func(in *Input) {
			in.SleepMins = flat(30, 450)
			for _, back := range nights {
				in.SleepMins[29-back] = new(419.0)
			}
		}
	}
	const breathM, hrvM, sdnnM, loadM = "trends.trends-breath.m", "trends.trends-hrv.m", "trends.trends-hrv-sdnn.m", "trends.trends-load.m"
	const recoveryM, rhrM, sleepM, hoursM = "trends.trends-recovery.m", "trends.trends-rhr.m", "trends.trends-sleep.m", "trends.trends-sleep-hrs.m"
	const oxygenM, stressM, tempM = "trends.trends-spo2.m", "trends.trends-stress.m", "trends.trends-temp.m"
	check(t, []rule{
		{"even", breath.is(flat(29, 13), flat(1, 16.5)), breathM, "even breathing"},
		{"shifting", breath.is(flat(29, 13), flat(1, 16.6)), breathM, "breath shifting"},
		{"nineteen days", breath.is(flat(19, 13)), breathM, ""},
		{"up", hrv.is(flat(29, 40), flat(1, 43.2)), hrvM, "trending up"},
		{"down", hrv.is(flat(29, 40), flat(1, 36.8)), hrvM, "drifting down"},
		{"steady", hrv.is(flat(29, 40), flat(1, 43)), hrvM, "holding steady"},
		{"no reading today", hrv.is(flat(29, 40), gap(1)), hrvM, ""},
		{"above", sdnn(20), sdnnM, "above your band"},
		{"nineteen days", sdnn(19), sdnnM, ""},
		{"two big days", load.is(flat(28, 5), flat(2, 12)), loadM, "two big days"},
		{"one big day", load.is(flat(29, 5), flat(1, 12)), loadM, "one big day"},
		{"no big day", load.is(flat(30, 5)), loadM, ""},
		{"good days", recovery.is(flat(15, 74), flat(15, 75)), recoveryM, "15 good days"},
		{"one good day", recovery.is(flat(29, 74), flat(1, 75)), recoveryM, "one good day"},
		{"no good day", recovery.is(flat(30, 74)), recoveryM, ""},
		{"beats down", resting.is(flat(29, 56), flat(1, 54)), rhrM, "two beats down"},
		{"beat up", resting.is(flat(29, 56), flat(1, 57)), rhrM, "one beat up"},
		{"at usual", resting.is(flat(30, 56)), rhrM, "right at usual"},
		{"solid", both(sleep.is(flat(30, 80)), asleep.is(flat(26, 420), flat(4, 419))), sleepM, "solid month"},
		{"five short", both(sleep.is(flat(30, 80)), asleep.is(flat(25, 420), flat(5, 419))), sleepM, "patchy month"},
		{"low mean", both(sleep.is(flat(30, 79)), asleep.is(flat(30, 420))), sleepM, "patchy month"},
		{"nineteen scores", sleep.is(flat(19, 90)), sleepM, ""},
		{"fridays", shortOn(0, 7, 14), hoursM, "short Fridays"},
		{"two fridays", shortOn(0, 7), hoursM, "no short pattern"},
		{"friday wins a tie", shortOn(0, 7, 14, 1, 8, 15), hoursM, "short Fridays"},
		{"more thursdays", shortOn(0, 7, 14, 1, 8, 15, 22), hoursM, "short Thursdays"},
		{"nineteen nights", asleep.is(flat(19, 100)), hoursM, ""},
		{"steady", both(oxygenLow.is(flat(30, 90)), oxygenAvg.is(flat(30, 95))), oxygenM, "steady oxygen"},
		{"dipped", both(oxygenLow.is(flat(29, 90), flat(1, 89)), oxygenAvg.is(flat(30, 95))), oxygenM, "oxygen dipped"},
		{"low", both(oxygenLow.is(flat(30, 90)), oxygenAvg.is(flat(30, 94.9))), oxygenM, "oxygen low"},
		{"no averages", oxygenLow.is(flat(30, 90)), oxygenM, ""},
		{"mostly low", stress.is(flat(10, 40), flat(20, 39)), stressM, "mostly low"},
		{"mixed", stress.is(flat(15, 40), flat(15, 39)), stressM, "mixed month"},
		{"up", stress.is(flat(16, 40), flat(14, 39)), stressM, "stress is up"},
		{"calm with gaps", stress.is(gap(10), flat(20, 39)), stressM, "mostly low"},
		{"warm", temp.is(flat(30, 0.21)), tempM, "a warm month"},
		{"steady", temp.is(flat(30, 0.2)), tempM, "steady all month"},
		{"cool", temp.is(flat(30, -0.21)), tempM, "a cool month"},
		{"nineteen days", temp.is(flat(19, 1)), tempM, ""},
	})
}

func TestTrendLongLines(t *testing.T) {
	halves := func(f field, first, last float64) func(*Input) { return f.is(flat(90, first), flat(90, last)) }
	weeks := func(first, last float64) func(*Input) {
		return func(in *Input) {
			for week := range 52 {
				value := first
				if week >= 39 {
					value = last
				}
				in.RecoveryYear = append(in.RecoveryYear, WeekAverage{Avg: &value, Days: 7})
			}
		}
	}
	const breath6, hrv6, recovery6, rhr6 = "trends.trends-breath.6m", "trends.trends-hrv.6m", "trends.trends-recovery.6m", "trends.trends-rhr.6m"
	const sleep6, oxygen6, stress6, year = "trends.trends-sleep.6m", "trends.trends-spo2.6m", "trends.trends-stress.6m", "trends.trends-recovery.y"
	check(t, []rule{
		{"stable", halves(breath, 14, 14.5), breath6, "stable"},
		{"rising", halves(breath, 14, 14.6), breath6, "breath rising"},
		{"easing", halves(breath, 14.6, 14), breath6, "breath easing"},
		{"rise", halves(hrv, 40, 42), hrv6, "slow rise"},
		{"fade", halves(hrv, 42, 40), hrv6, "slow fade"},
		{"steady", halves(hrv, 40, 41.9), hrv6, "holding steady"},
		{"fourteen each", hrv.is(gap(76), flat(14, 40), gap(76), flat(14, 45)), hrv6, "slow rise"},
		{"thirteen first", hrv.is(gap(77), flat(13, 40), flat(90, 45)), hrv6, ""},
		{"thirteen last", hrv.is(flat(90, 40), gap(77), flat(13, 45)), hrv6, ""},
		{"climb", halves(recovery, 60, 72), recovery6, "a steady climb"},
		{"steep", halves(recovery, 60, 73), recovery6, "a steep climb"},
		{"dip", halves(recovery, 63, 60), recovery6, "a slow dip"},
		{"steady", halves(recovery, 60, 62), recovery6, "holding steady"},
		{"down", halves(resting, 56, 55), rhr6, "drifting down"},
		{"up", halves(resting, 55, 56), rhr6, "creeping up"},
		{"steady", halves(resting, 55, 55.9), rhr6, "holding steady"},
		{"steady", halves(sleep, 80, 83), sleep6, "sleep is steady"},
		{"climbing", halves(sleep, 80, 84), sleep6, "sleep is climbing"},
		{"slipping", halves(sleep, 84, 80), sleep6, "sleep is slipping"},
		{"no dips", halves(oxygenLow, 90, 90), oxygen6, "no dips"},
		{"one dip", oxygenLow.is(flat(179, 90), flat(1, 89)), oxygen6, "one dip below 90"},
		{"dips", oxygenLow.is(flat(12, 89), flat(168, 90)), oxygen6, "12 dips below 90"},
		{"half a history", oxygenLow.is(flat(90, 90)), oxygen6, ""},
		{"calmer", halves(stress, 40, 37), stress6, "calmer lately"},
		{"rising", halves(stress, 37, 40), stress6, "stress is rising"},
		{"steady", halves(stress, 38, 40), stress6, "holding steady"},
		{"steady", weeks(70, 75), year, "a steady year"},
		{"rising", weeks(70, 75.1), year, "a rising year"},
		{"fading", weeks(75.1, 70), year, "a fading year"},
		{"no first part", func(in *Input) {
			weeks(70, 80)(in)
			for i := range yearPart {
				in.RecoveryYear[i] = WeekAverage{}
			}
		}, year, ""},
	})
}
