package steps

import (
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

var testDay = health.Day(2026, time.November, 5)

// at is a minute offset from the IST midnight of testDay.
func at(day time.Time, hour, minute int) time.Time {
	return day.Add(time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute)
}

func minute(day time.Time, hour, minute, count int) health.StepSample {
	return health.StepSample{At: at(day, hour, minute), Steps: count}
}

func goalOf(v int) *int { return &v }

func TestHourlyBucketsSumToTheDayTotal(t *testing.T) {
	samples := []health.StepSample{
		minute(testDay, 6, 10, 100),
		minute(testDay, 6, 40, 50),
		minute(testDay, 8, 0, 200),
		minute(testDay, 23, 59, 30),
	}
	day := Compute(testDay, samples, nil, at(testDay, 23, 59))
	sum := 0
	for _, v := range day.Hourly {
		sum += v
	}
	if sum != 380 || len(day.Hourly) != 24 {
		t.Fatalf("hourly %v sums to %d, want 24 buckets summing to 380", day.Hourly, sum)
	}
	if day.Hourly[6] != 150 || day.Hourly[8] != 200 || day.Hourly[23] != 30 {
		t.Fatalf("hourly = %v", day.Hourly)
	}
	if day.AsOfAt == nil || !day.AsOfAt.Equal(at(testDay, 23, 59)) {
		t.Fatalf("asOfAt = %v, want 23:59", day.AsOfAt)
	}
}

func TestNoSamplesGivesEmptyHourlyAndNullAsOf(t *testing.T) {
	day := Compute(testDay, nil, goalOf(10000), at(testDay, 12, 0))
	if day.Hourly != nil || day.AsOfAt != nil || day.GoalMetAt != nil || day.UsualByNow != nil {
		t.Fatalf("empty day = %+v, want nil hourly, asOfAt, goalMetAt, usualByNow", day)
	}
	if len(day.Totals30) != 0 {
		t.Fatalf("totals30 = %v, want none", day.Totals30)
	}
}

func TestFirstCrossingUsesTheMinuteNotTheHourEnd(t *testing.T) {
	samples := []health.StepSample{
		minute(testDay, 9, 10, 60),
		minute(testDay, 9, 11, 60),
		minute(testDay, 9, 12, 60),
	}
	day := Compute(testDay, samples, goalOf(150), at(testDay, 10, 0))
	if day.GoalMetAt == nil || !day.GoalMetAt.Equal(at(testDay, 9, 12)) {
		t.Fatalf("goalMetAt = %v, want 09:12", day.GoalMetAt)
	}
}

func TestNoCrossingGivesNullGoalMetAt(t *testing.T) {
	day := Compute(testDay, []health.StepSample{minute(testDay, 9, 0, 90)}, goalOf(100), at(testDay, 10, 0))
	if day.GoalMetAt != nil {
		t.Fatalf("goalMetAt = %v, want null below the goal", day.GoalMetAt)
	}
}

func TestZeroStepObservationRecordsButDoesNotAdvanceGoal(t *testing.T) {
	samples := []health.StepSample{
		minute(testDay, 7, 0, 100),
		minute(testDay, 7, 1, 0),
	}
	day := Compute(testDay, samples, goalOf(150), at(testDay, 8, 0))
	if day.AsOfAt == nil || !day.AsOfAt.Equal(at(testDay, 7, 1)) {
		t.Fatalf("asOfAt = %v, want the zero-step minute 07:01", day.AsOfAt)
	}
	if day.GoalMetAt != nil {
		t.Fatalf("goalMetAt = %v, want null", day.GoalMetAt)
	}
	if len(day.Totals30) != 1 || day.Totals30[0].Steps != 100 {
		t.Fatalf("totals30 = %+v, want one recorded day of 100", day.Totals30)
	}
}

func TestLateDataMovesAsOfOnlyIfNewer(t *testing.T) {
	older := []health.StepSample{
		minute(testDay, 9, 0, 10),
		minute(testDay, 8, 0, 10),
	}
	day := Compute(testDay, older, nil, at(testDay, 10, 0))
	if day.AsOfAt == nil || !day.AsOfAt.Equal(at(testDay, 9, 0)) {
		t.Fatalf("asOfAt = %v, want the newest 09:00", day.AsOfAt)
	}
}

func TestCurrentDayIgnoresMinutesAfterTheRequestInstant(t *testing.T) {
	samples := []health.StepSample{
		minute(testDay, 8, 0, 10),
		minute(testDay, 11, 0, 99),
	}
	day := Compute(testDay, samples, goalOf(50), at(testDay, 10, 0))
	if day.Hourly[11] != 0 || day.GoalMetAt != nil {
		t.Fatalf("future minute leaked into the day: hourly11=%d goalMetAt=%v", day.Hourly[11], day.GoalMetAt)
	}
	if day.AsOfAt == nil || !day.AsOfAt.Equal(at(testDay, 8, 0)) {
		t.Fatalf("asOfAt = %v, want 08:00", day.AsOfAt)
	}
}

func TestCorrectionBelowGoalClearsGoalMetAt(t *testing.T) {
	met := Compute(testDay, []health.StepSample{
		minute(testDay, 9, 0, 100), minute(testDay, 9, 5, 100),
	}, goalOf(150), at(testDay, 10, 0))
	if met.GoalMetAt == nil || !met.GoalMetAt.Equal(at(testDay, 9, 5)) {
		t.Fatalf("goalMetAt = %v, want 09:05", met.GoalMetAt)
	}
	corrected := Compute(testDay, []health.StepSample{
		minute(testDay, 9, 0, 100), minute(testDay, 9, 5, 20),
	}, goalOf(150), at(testDay, 10, 0))
	if corrected.GoalMetAt != nil {
		t.Fatalf("goalMetAt = %v, want null after the correction below the goal", corrected.GoalMetAt)
	}
}

func TestMissingDaysStayUnknownInTotals30(t *testing.T) {
	samples := []health.StepSample{
		minute(testDay, 9, 0, 100),
		minute(testDay.AddDate(0, 0, -2), 9, 0, 300),
	}
	day := Compute(testDay, samples, goalOf(1000), at(testDay, 10, 0))
	if len(day.Totals30) != 2 {
		t.Fatalf("totals30 = %+v, want only the two recorded days", day.Totals30)
	}
	if day.Totals30[0].DayKey != "2026-11-03" || day.Totals30[0].Steps != 300 {
		t.Fatalf("first total = %+v", day.Totals30[0])
	}
	if day.Totals30[1].DayKey != "2026-11-05" || day.Totals30[1].Steps != 100 {
		t.Fatalf("last total = %+v", day.Totals30[1])
	}
}

func TestTotals30Bands(t *testing.T) {
	samples := []health.StepSample{
		minute(testDay.AddDate(0, 0, -2), 9, 0, 1000),
		minute(testDay.AddDate(0, 0, -1), 9, 0, 800),
		minute(testDay, 9, 0, 799),
	}
	day := Compute(testDay, samples, goalOf(1000), at(testDay, 10, 0))
	want := []Band{BandMet, BandClose, BandLow}
	for i, total := range day.Totals30 {
		if total.Band == nil || *total.Band != want[i] {
			t.Fatalf("total %d band = %v, want %v", i, total.Band, want[i])
		}
		if total.Band == nil {
			continue
		}
	}
	withoutGoal := Compute(testDay, samples, nil, at(testDay, 10, 0))
	for _, total := range withoutGoal.Totals30 {
		if total.Band != nil {
			t.Fatalf("band without a goal = %v", *total.Band)
		}
	}
}

func TestUsualByNowIsTheMedianCumulativeByTheSameHour(t *testing.T) {
	var samples []health.StepSample
	for offset, steps := range []int{100, 300, 200} {
		day := testDay.AddDate(0, 0, -offset-1)
		samples = append(samples,
			minute(day, 8, 0, steps),
			minute(day, 14, 0, 5000),
		)
	}
	// At 10:00 only the 08:00 minutes count: 100, 300, 200 -> median 200.
	day := Compute(testDay, samples, nil, at(testDay, 10, 0))
	if day.UsualByNow == nil || *day.UsualByNow != 200 {
		t.Fatalf("usualByNow = %v, want 200", day.UsualByNow)
	}
	// At 15:00 the 14:00 minutes count too: 5100, 5300, 5200 -> median 5200.
	day = Compute(testDay, samples, nil, at(testDay, 15, 0))
	if day.UsualByNow == nil || *day.UsualByNow != 5200 {
		t.Fatalf("usualByNow = %v, want 5200", day.UsualByNow)
	}
}

func TestUsualByNowCountsAnEndedDayWhole(t *testing.T) {
	var samples []health.StepSample
	for offset, steps := range []int{100, 300, 200} {
		day := testDay.AddDate(0, 0, -offset-1)
		samples = append(samples,
			minute(day, 8, 0, steps),
			minute(day, 14, 0, 5000),
		)
	}
	// Asked at 01:00 the next day, the requested day is over: every hour
	// counts, not just the hours up to 01:00.
	day := Compute(testDay, samples, nil, at(testDay.AddDate(0, 0, 1), 1, 0))
	if day.UsualByNow == nil || *day.UsualByNow != 5200 {
		t.Fatalf("usualByNow = %v, want 5200", day.UsualByNow)
	}
}

func TestUsualByNowEvenCountRoundsHalfUp(t *testing.T) {
	samples := []health.StepSample{
		minute(testDay.AddDate(0, 0, -1), 8, 0, 100),
		minute(testDay.AddDate(0, 0, -2), 8, 0, 101),
	}
	day := Compute(testDay, samples, nil, at(testDay, 10, 0))
	if day.UsualByNow == nil || *day.UsualByNow != 101 {
		t.Fatalf("usualByNow = %v, want the rounded 101", day.UsualByNow)
	}
}

func TestUsualByNowIgnoresTheRequestedDay(t *testing.T) {
	day := Compute(testDay, []health.StepSample{minute(testDay, 8, 0, 9999)}, nil, at(testDay, 10, 0))
	if day.UsualByNow != nil {
		t.Fatalf("usualByNow = %v, want null with no prior recorded day", *day.UsualByNow)
	}
}

func TestHourlyKeepsZeroForAnEmptyHour(t *testing.T) {
	day := Compute(testDay, []health.StepSample{minute(testDay, 5, 0, 7)}, nil, at(testDay, 6, 0))
	if len(day.Hourly) != 24 || day.Hourly[5] != 7 || day.Hourly[6] != 0 {
		t.Fatalf("hourly = %v", day.Hourly)
	}
}

func TestDayKeyIsTheISTDate(t *testing.T) {
	// 2026-11-05 18:40 UTC is 2026-11-06 00:10 IST.
	late := time.Date(2026, time.November, 5, 18, 40, 0, 0, time.UTC)
	sample := health.StepSample{At: late, Steps: 12}
	day := Compute(health.DayOf(late), []health.StepSample{sample}, nil, late)
	if day.DayKey != "2026-11-06" || day.Hourly[0] != 12 {
		t.Fatalf("day = %+v, want 2026-11-06 with hour 0", day)
	}
	if day.Hourly[23] != 0 {
		t.Fatalf("hourly = %v, want the minute in hour 0", day.Hourly)
	}
}
