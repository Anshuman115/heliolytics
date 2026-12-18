package onfeet

import (
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func at(day time.Time, hour, minute int) time.Time {
	return day.Add(time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute)
}

func TestMinuteWithRunAndSitThenWalkStandSit(t *testing.T) {
	day := health.Day(2026, time.November, 30)
	minutes := []Minute{
		{At: at(day, 9, 0), Run: 1, Sit: 1},
		{At: at(day, 9, 1), Walk: 1},
		{At: at(day, 9, 2), Stand: 1},
		{At: at(day, 9, 3), Sit: 1},
	}
	got := Compute(day, minutes, nil)
	if got.DayKey != "2026-11-30" {
		t.Fatalf("dayKey = %q", got.DayKey)
	}
	if got.Coverage.RecordedMin != 4 || got.Coverage.OffWristMin != 0 {
		t.Fatalf("coverage = %+v", got.Coverage)
	}
	if got.Totals == nil {
		t.Fatal("totals = nil")
	}
	totals := *got.Totals
	if totals.RunMin != 1 || totals.WalkMin != 1 || totals.StandMin != 1 || totals.SitMin != 1 {
		t.Fatalf("totals = %+v", totals)
	}
	if totals.OnFeetMin != 3 || totals.LongestSitMin != 1 || totals.LongSit {
		t.Fatalf("totals = %+v", totals)
	}
	wantStart := at(day, 9, 3)
	if totals.LongestSitStartedAt == nil || !totals.LongestSitStartedAt.Equal(wantStart) {
		t.Fatalf("longestSitStartedAt = %v, want %v", totals.LongestSitStartedAt, wantStart)
	}
	if len(got.Hourly) != 1 {
		t.Fatalf("hourly = %+v", got.Hourly)
	}
	wantHour := Hour{Hour: 9, RunMin: 1, WalkMin: 1, StandMin: 1, SitMin: 1}
	if got.Hourly[0] != wantHour {
		t.Fatalf("hourly[0] = %+v, want %+v", got.Hourly[0], wantHour)
	}
}

func TestTwoThirtyMinuteSitsSplitByGapGiveLongestSit30(t *testing.T) {
	day := health.Day(2026, time.November, 30)
	minutes := make([]Minute, 0, 60)
	for i := range 30 {
		minutes = append(minutes, Minute{At: at(day, 6, i), Sit: 1})
		minutes = append(minutes, Minute{At: at(day, 8, i), Sit: 1})
	}
	got := Compute(day, minutes, nil)
	if got.Totals == nil {
		t.Fatal("totals = nil")
	}
	if got.Totals.SitMin != 60 || got.Totals.LongestSitMin != 30 || got.Totals.LongSit {
		t.Fatalf("totals = %+v", got.Totals)
	}
	wantStart := at(day, 6, 0)
	if got.Totals.LongestSitStartedAt == nil || !got.Totals.LongestSitStartedAt.Equal(wantStart) {
		t.Fatalf("longestSitStartedAt = %v, want earliest %v", got.Totals.LongestSitStartedAt, wantStart)
	}
	if len(got.Hourly) != 2 || got.Hourly[0].Hour != 6 || got.Hourly[0].SitMin != 30 ||
		got.Hourly[1].Hour != 8 || got.Hourly[1].SitMin != 30 {
		t.Fatalf("hourly = %+v", got.Hourly)
	}
}

func TestLongSitSwitchesAtSixtyUninterruptedMinutes(t *testing.T) {
	day := health.Day(2026, time.November, 30)
	cases := []struct {
		name    string
		minutes int
		longSit bool
		longest int
	}{
		{"59 minutes", 59, false, 59},
		{"60 minutes", 60, true, 60},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			minutes := make([]Minute, 0, tc.minutes)
			for i := range tc.minutes {
				minutes = append(minutes, Minute{At: at(day, 14, i), Sit: 1})
			}
			got := Compute(day, minutes, nil)
			if got.Totals == nil {
				t.Fatal("totals = nil")
			}
			if got.Totals.LongestSitMin != tc.longest || got.Totals.LongSit != tc.longSit {
				t.Fatalf("totals = %+v, want longest %d longSit %v", got.Totals, tc.longest, tc.longSit)
			}
			if len(got.Hourly) != 1 || got.Hourly[0].SitMin != tc.minutes {
				t.Fatalf("hourly = %+v", got.Hourly)
			}
		})
	}
}

func TestOffWristMinuteNotCountedHourlyCapAndNoDataNullTotals(t *testing.T) {
	day := health.Day(2026, time.November, 30)

	t.Run("off-wrist minute is not a class", func(t *testing.T) {
		off := at(day, 9, 5)
		minutes := []Minute{{At: off, Sit: 1}, {At: at(day, 9, 6), Walk: 1}}
		wear := []health.WearMinute{{At: off, OffWrist: true}}
		got := Compute(day, minutes, wear)
		if got.Coverage.RecordedMin != 1 || got.Coverage.OffWristMin != 1 {
			t.Fatalf("coverage = %+v", got.Coverage)
		}
		if got.Totals == nil || got.Totals.SitMin != 0 || got.Totals.WalkMin != 1 || got.Totals.LongestSitMin != 0 ||
			got.Totals.LongestSitStartedAt != nil {
			t.Fatalf("totals = %+v", got.Totals)
		}
		if len(got.Hourly) != 1 || got.Hourly[0] != (Hour{Hour: 9, WalkMin: 1}) {
			t.Fatalf("hourly = %+v", got.Hourly)
		}
		if len(got.OffWrist) != 1 || !got.OffWrist[0].StartedAt.Equal(off) ||
			!got.OffWrist[0].EndedAt.Equal(off.Add(time.Minute)) {
			t.Fatalf("offWrist = %+v", got.OffWrist)
		}
	})

	t.Run("hourly class counts never exceed 60", func(t *testing.T) {
		minutes := make([]Minute, 0, 60)
		for i := range 60 {
			minutes = append(minutes, Minute{At: at(day, 9, i), Sit: 1})
		}
		got := Compute(day, minutes, nil)
		if len(got.Hourly) != 1 {
			t.Fatalf("hourly = %+v", got.Hourly)
		}
		h := got.Hourly[0]
		if h.Hour != 9 || h.SitMin != 60 || h.RunMin > 60 || h.WalkMin > 60 || h.StandMin > 60 {
			t.Fatalf("hourly[0] = %+v", h)
		}
		if got.Coverage.RecordedMin != 60 {
			t.Fatalf("coverage = %+v", got.Coverage)
		}
	})

	t.Run("no data gives null totals and empty lists", func(t *testing.T) {
		got := Compute(day, nil, nil)
		if got.DayKey != "2026-11-30" || got.Totals != nil {
			t.Fatalf("day = %+v", got)
		}
		if got.Coverage != (Coverage{}) {
			t.Fatalf("coverage = %+v", got.Coverage)
		}
		if got.OffWrist == nil || len(got.OffWrist) != 0 || got.Hourly == nil || len(got.Hourly) != 0 {
			t.Fatalf("collections = offWrist %v hourly %v", got.OffWrist, got.Hourly)
		}
	})

	t.Run("unclassified minutes give null totals", func(t *testing.T) {
		minutes := []Minute{
			{At: at(day, 10, 0), Run: 2, Sit: 0},
			{At: at(day, 10, 1)},
		}
		got := Compute(day, minutes, nil)
		if got.Totals != nil || got.Coverage.RecordedMin != 0 {
			t.Fatalf("day = %+v", got)
		}
		if len(got.Hourly) != 1 || got.Hourly[0] != (Hour{Hour: 10}) {
			t.Fatalf("hourly = %+v", got.Hourly)
		}
	})
}

func TestClassificationPrecedenceAndUnclassifiedBreaksSitRun(t *testing.T) {
	day := health.Day(2026, time.November, 30)
	cases := []struct {
		name     string
		minute   Minute
		recorded int
		run      int
		walk     int
		stand    int
		sit      int
	}{
		{"run beats sit", Minute{Run: 1, Sit: 1}, 1, 1, 0, 0, 0},
		{"walk beats stand and sit", Minute{Walk: 1, Stand: 1, Sit: 1}, 1, 0, 1, 0, 0},
		{"stand beats sit", Minute{Stand: 1, Sit: 1}, 1, 0, 0, 1, 0},
		{"sit only", Minute{Sit: 1}, 1, 0, 0, 0, 1},
		{"values other than one are unclassified", Minute{Run: 2, Walk: 2, Stand: 2, Sit: 2}, 0, 0, 0, 0, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.minute.At = at(day, 10, 0)
			got := Compute(day, []Minute{tc.minute}, nil)
			if got.Coverage.RecordedMin != tc.recorded {
				t.Fatalf("recordedMin = %d, want %d", got.Coverage.RecordedMin, tc.recorded)
			}
			if tc.recorded == 0 {
				if got.Totals != nil || len(got.Hourly) != 1 || got.Hourly[0] != (Hour{Hour: 10}) {
					t.Fatalf("unclassified day = %+v", got)
				}
				return
			}
			if got.Totals == nil || got.Totals.RunMin != tc.run || got.Totals.WalkMin != tc.walk ||
				got.Totals.StandMin != tc.stand || got.Totals.SitMin != tc.sit {
				t.Fatalf("totals = %+v", got.Totals)
			}
		})
	}

	minutes := []Minute{
		{At: at(day, 10, 0), Sit: 1},
		{At: at(day, 10, 1), Sit: 1},
		{At: at(day, 10, 2), Sit: 1},
		{At: at(day, 10, 3)},
		{At: at(day, 10, 4), Sit: 1},
		{At: at(day, 10, 5), Sit: 1},
		{At: at(day, 10, 6), Sit: 1},
	}
	got := Compute(day, minutes, nil)
	if got.Totals == nil || got.Totals.SitMin != 6 || got.Totals.LongestSitMin != 3 {
		t.Fatalf("unclassified break totals = %+v", got.Totals)
	}
}

func TestHourlyListsOnlyHoursWithData(t *testing.T) {
	day := health.Day(2026, time.November, 30)
	minutes := []Minute{
		{At: at(day, 0, 30), Sit: 1},
		{At: at(day, 14, 0), Walk: 1},
		{At: at(day, 23, 59), Run: 1},
	}
	got := Compute(day, minutes, nil)
	if len(got.Hourly) != 3 || got.Hourly[0].Hour != 0 || got.Hourly[1].Hour != 14 || got.Hourly[2].Hour != 23 {
		t.Fatalf("hourly = %+v", got.Hourly)
	}
}

func TestOffWristMergesAdjacentMinutes(t *testing.T) {
	day := health.Day(2026, time.November, 30)
	wear := []health.WearMinute{
		{At: at(day, 7, 0), OffWrist: true},
		{At: at(day, 7, 1), OffWrist: true},
		{At: at(day, 7, 2), OffWrist: true},
		{At: at(day, 7, 3)},
		{At: at(day, 7, 5), OffWrist: true},
	}
	got := Compute(day, nil, wear)
	if got.Coverage.OffWristMin != 4 || got.Coverage.RecordedMin != 0 || got.Totals != nil {
		t.Fatalf("day = %+v", got)
	}
	want := []OffWrist{
		{StartedAt: at(day, 7, 0), EndedAt: at(day, 7, 3)},
		{StartedAt: at(day, 7, 5), EndedAt: at(day, 7, 6)},
	}
	if len(got.OffWrist) != len(want) {
		t.Fatalf("offWrist = %+v", got.OffWrist)
	}
	for i := range want {
		if !got.OffWrist[i].StartedAt.Equal(want[i].StartedAt) || !got.OffWrist[i].EndedAt.Equal(want[i].EndedAt) {
			t.Fatalf("offWrist[%d] = %+v, want %+v", i, got.OffWrist[i], want[i])
		}
	}
}
