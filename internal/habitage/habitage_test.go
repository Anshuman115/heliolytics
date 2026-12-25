package habitage

import (
	"math"
	"slices"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

var sunday = health.Day(2026, time.January, 11)

func near(t *testing.T, name string, got, want, tolerance float64) {
	t.Helper()
	if math.Abs(got-want) > tolerance {
		t.Fatalf("%s = %v, want %v", name, got, want)
	}
}

func inputs(resting, steps, regularity, sleep, strength float64, vo2 *float64) Inputs {
	return Inputs{RestingHR: &resting, Steps: &steps, VO2Max: vo2,
		Regularity: &regularity, Sleep: &sleep, Strength: &strength}
}

func TestFullScoreWorkedExample(t *testing.T) {
	in := inputs(58, 7000, 75, 400, 0, new(44.0))
	all := terms(in, 35, "male")
	for habit, want := range map[Habit]term{
		RestingHR:  {-0.1285, -0.1424, -0.1072},
		Steps:      {1.2245, 0.6123, 1.5},
		VO2Max:     {-0.9334, -1.1686, -0.7062},
		Regularity: {0.7094, 0.3547, 1.0641},
		Sleep:      {0.0724, 0.0362, 0.1086},
		Strength:   {},
	} {
		near(t, "centre", all[habit].centre, want.centre, 0.00006)
		near(t, "low", all[habit].low, want.low, 0.00006)
		near(t, "high", all[habit].high, want.high, 0.00006)
	}
	low, _, _ := total(all, func(t term) float64 { return t.low })
	high, _, _ := total(all, func(t term) float64 { return t.high })
	near(t, "raw low", 35+low, 34.81533, 0.00001)
	near(t, "raw high", 35+high, 36.11558, 0.00001)

	full := score(in, 35, "male", false)
	near(t, "estimate", 35+full.Offset, 35.56667, 0.00001)
	if health.RoundHalfUp(35+full.Offset) != 36 || full.Low != 34 || full.High != 38 || full.Capped {
		t.Fatalf("full = %+v", full)
	}
	early := score(in, 35, "male", true)
	if early.Offset != full.Offset || early.Low != 32 || early.High != 40 {
		t.Fatalf("early = %+v", early)
	}
	without := score(inputs(58, 7000, 75, 400, 0, nil), 35, "male", false)
	near(t, "without VO2", 35+without.Offset, 36.1267, 0.00005)
	if effect := without.Effects[VO2Max]; effect.Years != nil || effect.Observed != nil {
		t.Fatalf("absent VO2 effect = %+v", effect)
	}
	if effect := without.Effects[Strength]; effect.Years == nil || *effect.Years != 0 {
		t.Fatalf("no strength is a real zero, got %+v", effect)
	}
}

func TestCapsAndDirections(t *testing.T) {
	for _, tc := range []struct {
		in        Inputs
		fitness   float64
		estimate  float64
		low, high int
		capped    bool
	}{
		{inputs(55, 10000, 87, 450, 40, new(46.4)), -2.9569, 32.3623, 30, 34, false},
		{inputs(43, 10000, 90, 460, 105, new(55.0)), -5, 30.7463, 29, 33, true},
		{inputs(82, 3800, 65, 270, 0, new(26.0)), 5, 40, 38, 42, true},
	} {
		_, raw, _ := total(terms(tc.in, 35, "male"), func(t term) float64 { return t.centre })
		near(t, "fitness subtotal", clamp(raw, -5, 5), tc.fitness, 0.00005)
		got := score(tc.in, 35, "male", false)
		near(t, "estimate", 35+got.Offset, tc.estimate, 0.0001)
		if got.Low != tc.low || got.High != tc.high || got.Capped != tc.capped {
			t.Fatalf("score = %+v, want %d-%d capped=%v", got, tc.low, tc.high, tc.capped)
		}
		shown := 0.0
		for _, habit := range []Habit{RestingHR, Steps, VO2Max} {
			shown += *got.Effects[habit].Years
		}
		near(t, "shown fitness effects", shown, shrink*tc.fitness, 0.00005)
	}
}

func TestStepsBlendAtSixty(t *testing.T) {
	near(t, "steps at 60", stepsTerm(7000, 60).centre, -0.145, 0.001)
	near(t, "typical steps at 60", typical(Steps, 60, "male"), 6726, 0.001)
	if zero := sleepTerm(420).centre; zero != 0 || sleepTerm(600).centre != 0 {
		t.Fatalf("seven hours of sleep = %v, want 0", zero)
	}
	if held := strengthTerm(300); held != strengthTerm(135) {
		t.Fatalf("strength above 135 min = %+v", held)
	}
}

func TestPaceWorkedExample(t *testing.T) {
	earlier := []float64{-0.40, -0.30, -0.20}
	if got := paceOf(-0.50, -0.30, earlier); got != 1 {
		t.Fatalf("inside the noise = %v", got)
	}
	if got := paceOf(-0.60, -0.30, earlier); got != 0.5 {
		t.Fatalf("outside the noise = %v", got)
	}
	flat := []float64{0, 0, 0}
	if got := paceOf(0.25, 0, flat); got != 1.5 {
		t.Fatalf("a change equal to the noise limit = %v, want it projected to 1.5", got)
	}
	if paceOf(5, 0, flat) != 3 || paceOf(-5, 0, flat) != -1 {
		t.Fatal("pace is not limited to -1 and 3")
	}
}

func wornDay(start time.Time, minutes int) Day {
	d := Day{Start: start, Worn: make([]byte, WornBitmapBytes)}
	for minute := range minutes {
		d.Worn[minute/8] |= 1 << (minute % 8)
	}
	return d
}

// steady is a history of complete days that end when the Sunday starts, with
// sleep from 23:00 to 07:00.
func steady(days int) History {
	var h History
	for n := days; n > 0; n-- {
		d := wornDay(sunday.AddDate(0, 0, -n), minutesPerDay)
		d.Steps, d.NightLow = new(7000), new(58.0)
		h.Days = append(h.Days, d)
		h.Sleeps = append(h.Sleeps, MainSleep{Morning: d.Start, Minutes: 480})
		h.Stages = append(h.Stages, StageSpan{From: d.Start.Add(-time.Hour), To: d.Start.Add(7 * time.Hour), Asleep: true})
	}
	return h
}

func person(age int) Person { return Person{Age: &age, Sex: new("male")} }

func TestCoverageThresholds(t *testing.T) {
	for _, tc := range []struct{ days, nights, regularity int }{
		{30, 15, 2}, {60, 30, 3}, {90, 45, 4}, {120, 60, 6}, {180, 90, 8},
	} {
		got := Evaluate(sunday, person(35), steady(tc.days))
		c := got.Coverage
		if got.Withheld != "" || c.SpanDays != tc.days || c.RestingHR.Of != tc.nights ||
			c.Steps.Of != tc.nights || c.Sleep.Of != tc.nights || c.Regularity.Of != tc.regularity {
			t.Errorf("%d days: withheld %q, coverage %+v", tc.days, got.Withheld, c)
		}
		if got.Early != (tc.days < 180) {
			t.Errorf("%d days: early = %v", tc.days, got.Early)
		}
		if index := *got.Score.Effects[Regularity].Observed; index != 100 {
			t.Errorf("%d days: regularity = %v, want 100", tc.days, index)
		}
	}
	if got := Evaluate(sunday, person(35), steady(200)); got.Coverage.SpanDays != 180 || got.Coverage.Steps.N != 180 {
		t.Errorf("200 days: coverage %+v", got.Coverage)
	}
}

func TestBuildingAndFirstSunday(t *testing.T) {
	got := Evaluate(sunday, person(35), steady(29))
	if got.Withheld != Building || *got.Have != 29 || *got.Need != 30 || got.Score != nil ||
		!got.NextUpdate.Equal(sunday.AddDate(0, 0, 7)) {
		t.Fatalf("29 days = %+v", got)
	}
	got = Evaluate(sunday, person(35), steady(3))
	if !got.NextUpdate.Equal(sunday.AddDate(0, 0, 28)) {
		t.Fatalf("3 days: next update = %v", got.NextUpdate)
	}
	if got = Evaluate(sunday, person(35), History{}); got.Withheld != Building || *got.Have != 0 {
		t.Fatalf("no history = %+v", got)
	}
	late := steady(30)
	late.Days[0] = Day{Start: late.Days[0].Start, Worn: make([]byte, WornBitmapBytes)}
	late.Days[0].Worn[12*60/8] = 1
	if got = Evaluate(sunday, person(35), late); got.Coverage.SpanDays != 30 {
		t.Fatalf("first minute at noon: span = %d, want 30", got.Coverage.SpanDays)
	}
	late.Days[0].Worn[12*60/8] = 0
	late.Days[0].Worn[(12*60+8)/8] = 1
	if got = Evaluate(sunday, person(35), late); got.Coverage.SpanDays != 29 {
		t.Fatalf("first minute after noon: span = %d, want 29", got.Coverage.SpanDays)
	}
}

func TestWithholdingOrder(t *testing.T) {
	h := steady(60)
	for _, tc := range []struct {
		person Person
		want   Reason
	}{
		{Person{}, NeedsBirthDate},
		{Person{Age: new(19)}, AgeOutOfRange},
		{Person{Age: new(80), Sex: new("male")}, AgeOutOfRange},
		{Person{Age: new(35)}, NeedsSex},
		{Person{Age: new(35), Sex: new("female"), NotApplicable: true}, NotApplicable},
		{Person{Age: new(20), Sex: new("female")}, ""},
		{Person{Age: new(79), Sex: new("female")}, ""},
	} {
		if got := Evaluate(sunday, tc.person, h); got.Withheld != tc.want {
			t.Errorf("%+v: %q, want %q", tc.person, got.Withheld, tc.want)
		}
	}

	h = steady(30)
	for i := range h.Days {
		h.Days[i].NightLow, h.Days[i].Steps = nil, nil
	}
	h.Sleeps, h.Stages = nil, nil
	for i, days := range h.Days {
		if i%2 == 0 {
			h.Days[i] = wornDay(days.Start, 0)
		}
	}
	h.Days[0] = wornDay(h.Days[0].Start, 1)
	expect := func(want Reason, have, need int) {
		t.Helper()
		got := Evaluate(sunday, person(35), h)
		if got.Withheld != want || *got.Have != have || *got.Need != need {
			t.Fatalf("withheld %q %d of %d, want %q %d of %d", got.Withheld, *got.Have, *got.Need, want, have, need)
		}
	}
	expect(FewRestingHR, 0, 15)
	for i := range 15 {
		h.Days[i].NightLow = new(58.0)
	}
	expect(FewSteps, 0, 15)
	for i := range 15 {
		h.Days[i].Steps = new(0)
	}
	expect(FewRegularity, 0, 2)
	h.Days = append(h.Days[:21], steady(9).Days...)
	h.Stages = steady(9).Stages
	expect(FewRegularity, 1, 2)
	for i, d := range steady(30).Days {
		h.Days[i].Worn = d.Worn
	}
	h.Stages = steady(30).Stages
	expect(FewSleep, 0, 15)
	h.Sleeps = steady(15).Sleeps
	if got := Evaluate(sunday, person(35), h); got.Withheld != "" {
		t.Fatalf("complete = %q", got.Withheld)
	}
}

func TestRegularityPairs(t *testing.T) {
	h := History{}
	noon := sunday.Add(-12 * time.Hour)
	h.Stages = []StageSpan{
		{From: noon.AddDate(0, 0, -8), To: noon.AddDate(0, 0, -8).Add((7200 + 1440) * time.Minute), Asleep: true},
	}
	weeks := h.weeklyRegularity(sunday)
	if len(weeks) != 1 || weeks[0].index != 100 || !weeks[0].saturday.Equal(sunday.AddDate(0, 0, -1)) {
		t.Fatalf("7200 pairs = %+v", weeks)
	}
	h.Stages[0].To = h.Stages[0].To.Add(-time.Minute)
	if weeks = h.weeklyRegularity(sunday); len(weeks) != 0 {
		t.Fatalf("7199 pairs = %+v", weeks)
	}

	opposite := steady(9)
	opposite.Stages = nil
	for n := -9; n < 0; n++ {
		from := sunday.AddDate(0, 0, n)
		if n%2 == 0 {
			from = from.Add(-12 * time.Hour)
		}
		opposite.Stages = append(opposite.Stages, StageSpan{From: from, To: from.Add(12 * time.Hour), Asleep: true})
	}
	if weeks = opposite.weeklyRegularity(sunday); weeks[0].index != -100 {
		t.Fatalf("opposite days = %v, want -100", weeks[0].index)
	}

	overlap := steady(9)
	at := sunday.AddDate(0, 0, -3).Add(15 * time.Hour)
	before := overlap.weeklyRegularity(sunday)[0].index
	overlap.Stages = append(overlap.Stages,
		StageSpan{From: at, To: at.Add(90 * time.Second), Asleep: true},
		StageSpan{From: at.Add(90 * time.Second), To: at.Add(30 * time.Minute)})
	after := overlap.weeklyRegularity(sunday)[0].index
	near(t, "a two minute nap", before-after, 200*4.0/10080, 1e-9)
}

func TestRegularitySkipsDaysWithoutSleep(t *testing.T) {
	worn := steady(30)
	worn.Stages = nil
	if weeks := worn.weeklyRegularity(sunday); len(weeks) != 0 {
		t.Fatalf("heart rate without any sleep = %+v", weeks)
	}

	// Eight nights feed the newest week: nights 1 to 8 of steady(9).
	without := func(night int) History {
		h := steady(9)
		h.Stages = slices.Delete(h.Stages, night, night+1)
		return h
	}
	for _, night := range []int{1, 4} {
		if weeks := without(night).weeklyRegularity(sunday); len(weeks) != 1 || weeks[0].index != 100 {
			t.Fatalf("without night %d = %+v, want one week at 100", night, weeks)
		}
	}
	h := without(4)
	h.Days[7].Worn[120] = 0
	if weeks := h.weeklyRegularity(sunday); len(weeks) != 0 {
		t.Fatalf("one skipped night and 8 unworn minutes = %+v, want under 7,200 pairs", weeks)
	}

	h = without(4)
	nap := h.Days[4].Start.Add(-10 * time.Hour)
	h.Stages = append(h.Stages, StageSpan{From: nap, To: nap.Add(time.Hour), Asleep: true})
	weeks := h.weeklyRegularity(sunday)
	near(t, "a day with only a nap", weeks[0].index, 100-200*2.0*(60+480)/10080, 1e-9)
}

func TestRegularityNeedsEnoughWeeksWithSleep(t *testing.T) {
	h := steady(60)
	all := h.Stages
	h.Stages = all[60-22:]
	got := Evaluate(sunday, person(35), h)
	if got.Withheld != "" || got.Coverage.Regularity != (Count{3, 3}) || *got.Score.Effects[Regularity].Observed != 100 {
		t.Fatalf("three weeks of sleep = %q %+v", got.Withheld, got.Coverage.Regularity)
	}
	h.Stages = all[60-15:]
	if got = Evaluate(sunday, person(35), h); got.Withheld != FewRegularity || *got.Have != 2 || *got.Need != 3 {
		t.Fatalf("two weeks of sleep = %q %+v", got.Withheld, got.Coverage.Regularity)
	}
}

func TestVO2WindowAndCount(t *testing.T) {
	h := steady(180)
	start := sunday.Add(-90 * 24 * time.Hour)
	h.VO2 = []VO2Workout{{start, 42}, {sunday.Add(-time.Hour), 46}, {sunday, 90}, {start.Add(-time.Second), 90}, {start.Add(time.Hour), 0}}
	got := Evaluate(sunday, person(35), h)
	if got.Coverage.VO2Workouts != (Count{2, 3}) || got.Score.Effects[VO2Max].Observed != nil {
		t.Fatalf("two workouts = %+v", got.Coverage.VO2Workouts)
	}
	h.VO2 = append(h.VO2, VO2Workout{start.Add(2 * time.Hour), 44})
	got = Evaluate(sunday, person(35), h)
	if observed := got.Score.Effects[VO2Max].Observed; observed == nil || *observed != 44 {
		t.Fatalf("three workouts = %v, want 44", observed)
	}
}

func TestStrengthIsSpreadOverTheWholeWindow(t *testing.T) {
	h := steady(60)
	h.Strength = []StrengthWorkout{{sunday.AddDate(0, 0, -3), 3600}, {sunday.AddDate(0, 0, -60), 3600}, {sunday, 3600}}
	got := Evaluate(sunday, person(35), h)
	near(t, "strength", *got.Score.Effects[Strength].Observed, 14, 1e-9)
}

func TestPaceNeedsFourBlocks(t *testing.T) {
	if got := Evaluate(sunday, person(35), steady(119)); got.Score == nil || got.Pace != nil {
		t.Fatalf("119 days: score %v pace %v", got.Score, got.Pace)
	}
	h := steady(120)
	if got := Evaluate(sunday, person(35), h); got.Pace == nil || *got.Pace != 1 {
		t.Fatalf("120 steady days: pace %v", got.Pace)
	}
	for i := 90; i < 120; i++ {
		h.Days[i].Steps = new(10000)
	}
	if got := Evaluate(sunday, person(35), h); got.Pace == nil || *got.Pace >= 1 {
		t.Fatalf("more steps lately: pace %v, want below 1", got.Pace)
	}
	for i := 90; i < 100; i++ {
		h.Days[i].Steps = nil
	}
	if got := Evaluate(sunday, person(35), h); got.Score == nil || got.Pace != nil {
		t.Fatalf("20 step days in the last block: pace %v, want nil", got.Pace)
	}
}

func TestEvidenceGrowsWithHistoryOnly(t *testing.T) {
	h := steady(60)
	before := Evaluate(sunday, person(35), h).Coverage.Evidence()
	h.Days[10].Steps = new(20000)
	if after := Evaluate(sunday, person(35), h).Coverage.Evidence(); after != before {
		t.Fatalf("a correction changed the evidence: %d to %d", before, after)
	}
	if after := Evaluate(sunday, person(35), steady(61)).Coverage.Evidence(); after <= before {
		t.Fatalf("one more day did not add evidence: %d to %d", before, after)
	}
}

func TestSunday(t *testing.T) {
	for offset := range 7 {
		if got := Sunday(sunday.AddDate(0, 0, offset).Add(23 * time.Hour)); !got.Equal(sunday) {
			t.Fatalf("day %d belongs to %v", offset, got)
		}
	}
}
