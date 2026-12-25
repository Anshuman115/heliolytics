package notes

import (
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

// friday is the note's day in every case.
var friday = time.Date(2026, time.December, 25, 0, 0, 0, 0, health.IST)

type rule struct {
	name string
	set  func(*Input)
	slot string
	want string
}

func check(t *testing.T, rules []rule) {
	t.Helper()
	for _, r := range rules {
		t.Run(r.slot+"/"+r.name, func(t *testing.T) {
			in := Input{Day: friday, Today: friday}
			r.set(&in)
			got, ok := Lines(in)[r.slot]
			if got != r.want || ok != (r.want != "") {
				t.Fatalf("line = %q (present %t), want %q", got, ok, r.want)
			}
		})
	}
}

// flat is n days of one value.
func flat(n int, value float64) Series {
	out := make(Series, n)
	for i := range out {
		out[i] = new(value)
	}
	return out
}

func join(parts ...Series) Series {
	var out Series
	for _, part := range parts {
		out = append(out, part...)
	}
	return out
}

func gap(n int) Series { return make(Series, n) }

func values(n int, value float64) []float64 {
	out := make([]float64, n)
	for i := range out {
		out[i] = value
	}
	return out
}

func band(low, high float64) Band { return Band{Low: &low, High: &high} }

func pastDay(in *Input) { in.Today = friday.AddDate(0, 0, 1) }

func TestLinesNothingKnownOrFuture(t *testing.T) {
	for name, today := range map[string]time.Time{"today": friday, "past": friday.AddDate(0, 0, 3)} {
		if got := Lines(Input{Day: friday, Today: today}); len(got) != 0 {
			t.Fatalf("%s without values = %v, want none", name, got)
		}
	}
	future := Input{Day: friday, Today: friday.AddDate(0, 0, -1), Readiness: flat(1, 80), Stress: flat(1, 20)}
	if got := Lines(future); len(got) != 0 {
		t.Fatalf("future day = %v, want none", got)
	}
}

func TestTodayLines(t *testing.T) {
	const today, rows, week = "today.today", "today.related-rows", "today.your-week.week-story-page"
	score := func(value float64) func(*Input) { return func(in *Input) { in.Readiness = flat(1, value) } }
	night := func(points ...[]float64) func(*Input) {
		return func(in *Input) {
			in.HRVBand = band(40, 50)
			for _, part := range points {
				in.NightHRV = append(in.NightHRV, part...)
			}
		}
	}
	steps := func(recorded, elapsed, total, last, lastDays int) func(*Input) {
		return func(in *Input) {
			in.Week = &WeekSteps{Recorded: recorded, Elapsed: elapsed, Steps: total, LastWeek: last, LastWeekDays: lastDays}
		}
	}
	check(t, []rule{
		{"past day wins", func(in *Input) { score(80)(in); in.Wakes = new(4); pastDay(in) }, today, "Fri 25"},
		{"past day without score", func(in *Input) { in.Wakes = new(4); pastDay(in) }, today, ""},
		{"woke before train", func(in *Input) { score(80)(in); in.Wakes = new(3) }, today, "woke 3×"},
		{"two wakes", func(in *Input) { score(80)(in); in.Wakes = new(2) }, today, "steady"},
		{"train from", score(75), today, "steady"},
		{"train to", score(87), today, "steady"},
		{"push", score(88), today, "you today"},
		{"easy", score(74), today, "you today"},
		{"woke without score", func(in *Input) { in.Wakes = new(4) }, today, ""},

		{"ninety percent inside", night(values(18, 45), values(2, 20)), rows, "steady all night"},
		{"low", night(values(17, 45), values(3, 36)), rows, "dipped low"},
		{"high", night(values(17, 45), values(3, 55.1)), rows, "ran high"},
		{"mostly high", night(values(10, 45), values(1, 30), values(9, 60)), rows, "ran high"},
		{"outside by a little", night(values(17, 45), values(3, 38)), rows, ""},
		{"few points", night(values(11, 45)), rows, ""},
		{"no usual range", func(in *Input) { in.NightHRV = values(20, 45) }, rows, ""},
		{"past day", func(in *Input) { in.HRV = flat(1, 45); pastDay(in) }, rows, "Fri 25 on every screen"},

		{"full week on the limit", steps(7, 7, 77000, 70000, 7), week, "a strong week"},
		{"flat week", steps(7, 7, 76000, 70000, 7), week, ""},
		{"running week per day", steps(5, 5, 55000, 70000, 7), week, "a strong week"},
		{"four recorded", steps(4, 7, 99000, 70000, 7), week, ""},
		{"missing days last week", steps(7, 7, 73500, 50000, 5), week, ""},
		{"five days last week", steps(7, 7, 77000, 50000, 5), week, "a strong week"},
		{"four days last week", steps(7, 7, 99000, 40000, 4), week, ""},
		{"no last week", func(in *Input) { in.Week = &WeekSteps{Recorded: 7, Elapsed: 7, Steps: 9} }, week, ""},
		{"empty last week", steps(7, 7, 99000, 0, 7), week, ""},
	})
}

func TestDayDetailLines(t *testing.T) {
	const body, day, stress = "day-details.body", "day-details.day", "day-details.stress"
	const night, recovery = "day-details.t4-night", "day-details.t3-recovery"
	signals := func(vals ...float64) func(*Input) {
		return func(in *Input) {
			for _, value := range vals {
				in.Overnight = append(in.Overnight, Signal{Value: &value, Band: band(10, 20)})
			}
		}
	}
	load := func(usual, value float64) func(*Input) {
		return func(in *Input) { in.Load = join(flat(30, usual), flat(1, value)) }
	}
	past := func(set func(*Input)) func(*Input) { return func(in *Input) { set(in); pastDay(in) } }
	pressure := func(value float64) func(*Input) { return func(in *Input) { in.Stress = flat(1, value) } }
	score := func(value float64, average int) func(*Input) {
		return func(in *Input) { in.Readiness, in.RecoveryAverage = flat(1, value), &average }
	}
	check(t, []rule{
		{"edges are normal", signals(10, 20, 15, 12), body, ""},
		{"one", signals(9.9, 15), body, "one off"},
		{"four", signals(9, 21, 30, 1), body, "four off"},
		{"no range", func(in *Input) { in.Overnight = []Signal{{Value: new(5.0)}} }, body, ""},
		{"no value", func(in *Input) { in.Overnight = []Signal{{Band: band(1, 2)}} }, body, ""},

		{"heavy from", load(5, 14), day, "a heavy day"},
		{"above usual", load(5, 13.9), day, "a steady push"},
		{"at usual", load(5, 5), day, "a light day"},
		{"past hard", past(load(5, 14)), day, "a hard friday"},
		{"past steady", past(load(5, 6)), day, "a steady friday"},
		{"past light", past(load(5, 4)), day, "a light friday"},
		{"no load", func(in *Input) { in.Load = join(flat(30, 5), gap(1)) }, day, ""},
		{"short history", func(in *Input) { in.Load = flat(20, 5) }, day, ""},
		{"enough history", func(in *Input) { in.Load = flat(21, 5) }, day, "a light day"},
		{"heavy needs no history", func(in *Input) { in.Load = flat(1, 15) }, day, "a heavy day"},

		{"calm", pressure(39.9), stress, "calm day"},
		{"up from", pressure(40), stress, "stress is up"},
		{"up to", pressure(79.9), stress, "stress is up"},
		{"high from", pressure(80), stress, "ease off"},
		{"trend row agrees", pressure(40), "trends.trends-stress.day", "stress is up"},

		{"two wakes", func(in *Input) { in.Wakes = new(2) }, night, ""},
		{"three wakes", func(in *Input) { in.Wakes = new(3) }, night, "woke 3 times"},

		{"rest", score(59, 59), recovery, "body is fighting"},
		{"five away", score(65, 70), recovery, "holding steady"},
		{"six away", score(64, 70), recovery, ""},
		{"no average", func(in *Input) { in.Readiness = flat(1, 70) }, recovery, ""},
	})
}

func TestHealthMetricLines(t *testing.T) {
	const breathing, distance = "health-metrics.breathing-disturbances", "health-metrics.distance"
	const vitals, feet = "health-metrics.night-vitals", "health-metrics.on-your-feet"
	const regularity, steps = "health-metrics.regularity", "health-metrics.steps"
	const recover = "health-metrics.time-to-recover.hours-left"
	perHour := func(now float64, week ...float64) func(*Input) {
		return func(in *Input) {
			in.BreathingPerHour, in.BreathingBand = &now, band(1, 2)
			for _, value := range append(week, now) {
				in.BreathingWeek = append(in.BreathingWeek, &value)
			}
		}
	}
	route := func(meters, total float64) func(*Input) {
		return func(in *Input) { in.RouteDistanceM, in.DistanceM = meters, &total }
	}
	settle := func(bpm float64, after time.Duration) func(*Input) {
		return func(in *Input) {
			in.NightStart, in.NightEnd, in.NightHRMin = friday, friday.Add(8*time.Hour), new(50)
			in.NightHR = []Point{{friday, 70}, {friday.Add(after), bpm}, {friday.Add(7 * time.Hour), 50}}
		}
	}
	regular := func(index, shift int) func(*Input) {
		return func(in *Input) { in.RegularityIndex, in.OnsetShiftMin = &index, &shift }
	}
	walked := func(count, goal, usual int) func(*Input) {
		return func(in *Input) { in.Steps, in.StepsGoal, in.UsualSteps = &count, &goal, &usual }
	}
	left := func(hours int, done bool) func(*Input) {
		return func(in *Input) { in.RecoveryHoursLeft, in.Recovered = &hours, &done }
	}
	check(t, []rule{
		{"inside", perHour(2), breathing, "a quiet night"},
		{"below", perHour(0.9), breathing, ""},
		{"above once", perHour(2.1, 1, 1.5), breathing, "just one night"},
		{"above twice", perHour(2.1, 1, 3), breathing, "a run of them"},
		{"no range", func(in *Input) { in.BreathingPerHour = new(1.0) }, breathing, ""},

		{"half", route(500, 1000), distance, "phone came along"},
		{"under half", route(499, 1000), distance, ""},
		{"no route", route(0, 0), distance, ""},
		{"no total", func(in *Input) { in.RouteDistanceM = 100 }, distance, ""},

		{"early", settle(55, time.Hour), vitals, "settled early"},
		{"middle is late", settle(55, 4*time.Hour), vitals, "settled late"},
		{"near is not enough", settle(55.1, time.Hour), vitals, "settled late"},
		{"no minimum", func(in *Input) { settle(55, time.Hour)(in); in.NightHRMin = nil }, vitals, ""},

		{"long sit", func(in *Input) { in.LongSit = true }, feet, "move a little"},
		{"no long sit", func(*Input) {}, feet, ""},

		{"later", regular(90, 120), regularity, "bedtime moved 2h"},
		{"earlier rounds", regular(90, -170), regularity, "bedtime moved 3h"},
		{"steady", regular(70, 119), regularity, "steady bedtimes"},
		{"not regular", regular(69, 10), regularity, ""},
		{"few nights", func(*Input) {}, regularity, ""},

		{"easy win", walked(11000, 10000, 1), steps, "an easy win"},
		{"just made it", walked(10999, 10000, 1), steps, "just made it"},
		{"ahead", walked(1100, 10000, 1000), steps, "ahead of usual"},
		{"as usual", walked(750, 10000, 1000), steps, ""},
		{"behind", walked(749, 10000, 1000), steps, "a short walk helps"},
		{"no goal", func(in *Input) { in.Steps, in.UsualSteps = new(10), new(100) }, steps, "a short walk helps"},
		{"past day short", func(in *Input) { walked(10, 100, 100)(in); pastDay(in) }, steps, ""},
		{"past day met", func(in *Input) { walked(100, 100, 100)(in); pastDay(in) }, steps, "just made it"},
		{"no steps", func(in *Input) { in.StepsGoal = new(5) }, steps, ""},

		{"six hours", left(6, false), recover, "walks are fine"},
		{"five hours", left(5, false), recover, ""},
		{"recovered", left(9, true), recover, ""},
	})
}

func TestSleepLines(t *testing.T) {
	const morning, plan, buzz = "sleep.morning-summary", "sleep.sleep-plan", "sleep.wake-buzz"
	const nap = "sleep.adjust-sleep.02-nap-trim"
	woke := func(late, early, asleep int) func(*Input) {
		return func(in *Input) {
			in.Morning = &Morning{LateMin: &late, EarlyMin: &early, AsleepMin: asleep, NeedMin: 480}
		}
	}
	planned := func(worn int, wake string) func(*Input) {
		return func(in *Input) {
			in.HasSleepPlan, in.NightsWorn, in.NightsOf, in.PlanWake = new(true), worn, 14, wake
		}
	}
	rated := func(asleep, staying Rating) func(*Input) {
		return func(in *Input) { in.AsleepRating, in.StayingAsleep = asleep, staying }
	}
	dip := func(bpm float64) func(*Input) { return func(in *Input) { in.NapHRDrop = &bpm } }
	check(t, []rule{
		{"late wins", woke(60, 30, 500), morning, "late night"},
		{"early wins", woke(59, 10, 500), morning, "up early"},
		{"hit", woke(59, 9, 480), morning, "plan hit"},
		{"an hour short", woke(0, 0, 420), morning, "a little short"},
		{"more than an hour short", woke(0, 0, 419), morning, ""},
		{"no plan", func(*Input) {}, morning, ""},

		{"learning", planned(13, "06:30"), plan, "learning you"},
		{"learned", planned(14, "06:30"), plan, ""},
		{"no plan", func(in *Input) { in.HasSleepPlan = new(false); in.NightsOf = 14 }, plan, ""},
		{"wake", planned(14, "06:30"), buzz, "plan wake is 06:30"},
		{"day off", planned(14, ""), buzz, ""},
		{"no plan", func(in *Input) { in.HasSleepPlan = new(false) }, buzz, "no plan yet"},
		{"unread plan", func(*Input) {}, buzz, ""},
		{"past day", func(in *Input) { planned(3, "06:30")(in); pastDay(in) }, buzz, ""},

		{"flat", dip(4.9), nap, "heart rate barely dropped"},
		{"real", dip(5), nap, "a real dip"},
		{"no nap", func(*Input) {}, nap, ""},

		{"fine with two wakes", func(in *Input) { rated(Fine, Fine)(in); in.Wakes = new(2) }, sleepFactorsSlot, "all night, all right"},
		{"fine with three wakes", func(in *Input) { rated(Fine, Fine)(in); in.Wakes = new(3) }, sleepFactorsSlot, ""},
		{"fine, wakes unknown", rated(Fine, Fine), sleepFactorsSlot, ""},
		{"a little", rated(HoldingBack, HoldingBackALittle), sleepFactorsSlot, "a few breaks"},
		{"broken", rated(Fine, HoldingBack), sleepFactorsSlot, "a broken night"},
		{"short but unbroken", func(in *Input) { rated(HoldingBack, Fine)(in); in.Wakes = new(0) }, sleepFactorsSlot, ""},
		{"one unrated", rated(Fine, Unrated), sleepFactorsSlot, ""},
	})
}

func TestActivityLines(t *testing.T) {
	const slot = "workouts.summary.a1"
	did := func(activity Activity) func(*Input) {
		return func(in *Input) { activity.ID = "a1"; in.Activities = []Activity{activity} }
	}
	hr := func(start, end int) func(*Input) {
		return did(Activity{MindBody: true, StartHR: &start, EndHR: &end})
	}
	run := func(splits ...int) func(*Input) { return did(Activity{RunSplitSec: splits}) }
	check(t, []rule{
		{"sets first", did(Activity{Sets: 8, Rounds: []Round{{1, 150}}}), slot, "eight sets done"},
		{"one set", did(Activity{Sets: 1}), slot, "one set done"},
		{"many sets", did(Activity{Sets: 24}), slot, "twenty-four sets done"},
		{"hardest round", did(Activity{Rounds: []Round{{1, 150}, {6, 171}, {7, 160}}}), slot, "round 6 hurt"},
		{"round tie", did(Activity{Rounds: []Round{{4, 171}, {2, 171}}}), slot, "round 2 hurt"},
		{"settled", hr(80, 70), slot, "settled well"},
		{"easing", hr(80, 71), slot, "easing down"},
		{"busy", hr(80, 80), slot, "still busy"},
		{"no heart rate", did(Activity{MindBody: true}), slot, ""},
		{"faster", run(305, 300), slot, "negative split"},
		{"even", run(304, 300), slot, "even pace"},
		{"slower, middle dropped", run(300, 900, 305), slot, "fast start"},
		{"one split", run(300), slot, ""},
		{"long walk", did(Activity{DetectedWalk: true, DurationSec: 1800}), slot, "the long way home"},
		{"short walk", did(Activity{DetectedWalk: true, DurationSec: 1799}), slot, "a quick walk"},
		{"anything else", did(Activity{DurationSec: 4000}), slot, ""},
	})
}

func TestWords(t *testing.T) {
	for n, want := range map[int]string{0: "zero", 5: "five", 19: "nineteen", 20: "twenty", 37: "thirty-seven", 99: "ninety-nine", 100: "100"} {
		if got := words(n); got != want {
			t.Errorf("words(%d) = %q, want %q", n, got, want)
		}
	}
}
