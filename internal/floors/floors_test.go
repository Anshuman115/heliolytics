package floors

import (
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func floorMinute(day time.Time, hour, minute, floors int) Minute {
	return Minute{At: day.Add(time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute), Floors: floors}
}

func TestComputeCrossingBackfillAndHourly(t *testing.T) {
	day := health.Day(2026, time.November, 30)
	minutes := []Minute{
		floorMinute(day, 5, 50, 1),
		floorMinute(day, 6, 0, 9),
		floorMinute(day, 6, 1, 1),
		floorMinute(day, 6, 2, 2),
	}
	got := Compute(day, minutes, []DailyTotal{{DayKey: "2026-11-30", Floors: 13}})
	if got.DayKey != "2026-11-30" || got.Goal != 10 || got.Total == nil || *got.Total != 13 {
		t.Fatalf("day = %+v", got)
	}
	wantMet := day.Add(6 * time.Hour)
	if got.GoalMetAt == nil || !got.GoalMetAt.Equal(wantMet) {
		t.Fatalf("goalMetAt = %v, want 06:00 IST", got.GoalMetAt)
	}
	if got.AsOfAt == nil || !got.AsOfAt.Equal(day.Add(6*time.Hour+2*time.Minute)) {
		t.Fatalf("asOfAt = %v, want 06:02 IST", got.AsOfAt)
	}
	if len(got.Hourly) != 24 || got.Hourly[5].Floors != 1 || got.Hourly[6].Floors != 12 || got.Hourly[0].Hour != 0 {
		t.Fatalf("hourly = %+v", got.Hourly)
	}
	if len(got.Totals30) != 1 || got.Totals30[0].Classification != health.BandMet {
		t.Fatalf("totals30 = %+v", got.Totals30)
	}
}

func TestComputeClassificationSharesStepsBands(t *testing.T) {
	day := health.Day(2026, time.November, 30)
	cases := []struct {
		floors int
		want   string
	}{
		{7, health.BandLow},
		{8, health.BandClose},
		{9, health.BandClose},
		{10, health.BandMet},
	}
	daily := make([]DailyTotal, 0, len(cases))
	for i, tc := range cases {
		daily = append(daily, DailyTotal{DayKey: day.AddDate(0, 0, -i).Format(health.DateLayout), Floors: tc.floors})
	}
	got := Compute(day, nil, daily)
	for i, tc := range cases {
		if got.Totals30[i].Classification != tc.want {
			t.Fatalf("floors %d band = %q, want %q", tc.floors, got.Totals30[i].Classification, tc.want)
		}
	}
}

func TestComputeNoMinutesNullsTotalAndEmptyHourly(t *testing.T) {
	day := health.Day(2026, time.November, 30)
	got := Compute(day, nil, nil)
	if got.Total != nil || got.AsOfAt != nil || got.GoalMetAt != nil {
		t.Fatalf("empty day = %+v, want null total and timestamps", got)
	}
	if got.Hourly == nil || len(got.Hourly) != 0 || got.Totals30 == nil || len(got.Totals30) != 0 {
		t.Fatalf("empty collections = hourly %v totals30 %v", got.Hourly, got.Totals30)
	}
}

func TestComputeFirstCrossingAtLaterMinute(t *testing.T) {
	day := health.Day(2026, time.November, 30)
	minutes := []Minute{
		floorMinute(day, 6, 0, 9),
		floorMinute(day, 6, 1, 1),
	}
	got := Compute(day, minutes, nil)
	want := day.Add(6*time.Hour + time.Minute)
	if got.GoalMetAt == nil || !got.GoalMetAt.Equal(want) {
		t.Fatalf("goalMetAt = %v, want 06:01 IST", got.GoalMetAt)
	}
}
