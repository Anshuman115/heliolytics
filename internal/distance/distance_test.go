package distance

import (
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func at(day time.Time, hour, minute int) time.Time {
	return day.Add(time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute)
}

func TestStrapAndRouteMinutesGiveTotal(t *testing.T) {
	day := health.Day(2026, time.November, 30)
	workoutStart := at(day, 11, 0)
	workoutEnd := at(day, 11, 2)
	minutes := []Minute{
		{At: at(day, 10, 0), DistanceCm: 7038},
		{At: workoutStart, DistanceCm: 4000},
	}
	workouts := []Workout{{
		ID:        "act_01J",
		StartedAt: workoutStart,
		EndedAt:   workoutEnd,
		Samples: []Sample{
			{TS: workoutStart, DistanceM: new(0)},
			{TS: at(day, 11, 1), DistanceM: new(90)},
		},
	}}
	got := Compute(day, minutes, workouts)
	if got.DayKey != "2026-11-30" {
		t.Fatalf("dayKey = %q", got.DayKey)
	}
	if got.TotalM == nil || *got.TotalM != 160.38 {
		t.Fatalf("totalM = %v, want 160.38", got.TotalM)
	}
	wantHourly := []Hour{
		{Hour: 10, RouteM: 0, StrapM: 70.38},
		{Hour: 11, RouteM: 90, StrapM: 0},
	}
	if len(got.Hourly) != len(wantHourly) {
		t.Fatalf("hourly = %+v, want %+v", got.Hourly, wantHourly)
	}
	sum := 0.0
	for i := range wantHourly {
		if got.Hourly[i] != wantHourly[i] {
			t.Fatalf("hourly[%d] = %+v, want %+v", i, got.Hourly[i], wantHourly[i])
		}
		sum += got.Hourly[i].RouteM + got.Hourly[i].StrapM
	}
	if rounded := round2(sum); rounded != *got.TotalM {
		t.Fatalf("hourly sum = %v, want totalM %v", rounded, *got.TotalM)
	}
	if len(got.RouteIDs) != 1 || got.RouteIDs[0] != "act_01J" {
		t.Fatalf("routeIds = %v", got.RouteIDs)
	}
	last := got.Totals30[len(got.Totals30)-1]
	if len(got.Totals30) != TotalsDays || last.DayKey != "2026-11-30" || last.M == nil || *last.M != 160.38 {
		t.Fatalf("totals30 last = %+v, len=%d", last, len(got.Totals30))
	}
	if last.Classification != nil {
		t.Fatalf("classification = %v, want nil with one valued day", *last.Classification)
	}
}

func TestHourlySumsEqualTotalAcrossHours(t *testing.T) {
	day := health.Day(2026, time.November, 30)
	minutes := []Minute{
		{At: at(day, 6, 5), DistanceCm: 1234},
		{At: at(day, 7, 10), DistanceCm: 2000},
		{At: at(day, 23, 59), DistanceCm: 500},
	}
	got := Compute(day, minutes, nil)
	if got.TotalM == nil || *got.TotalM != 37.34 {
		t.Fatalf("totalM = %v, want 37.34", got.TotalM)
	}
	sum := 0.0
	for _, h := range got.Hourly {
		sum += h.RouteM + h.StrapM
	}
	if round2(sum) != *got.TotalM {
		t.Fatalf("hourly sum = %v, want %v; hourly=%+v", sum, *got.TotalM, got.Hourly)
	}
	if len(got.Hourly) != 3 || got.Hourly[0].Hour != 6 || got.Hourly[1].Hour != 7 || got.Hourly[2].Hour != 23 {
		t.Fatalf("hourly = %+v", got.Hourly)
	}
}

func TestNoSourceGivesNullTotalAndEmptyCollections(t *testing.T) {
	day := health.Day(2026, time.November, 30)
	got := Compute(day, nil, nil)
	if got.DayKey != "2026-11-30" || got.TotalM != nil {
		t.Fatalf("day = %+v, want null total", got)
	}
	if got.Hourly == nil || len(got.Hourly) != 0 || got.RouteIDs == nil || len(got.RouteIDs) != 0 {
		t.Fatalf("empty collections = hourly %v routeIds %v", got.Hourly, got.RouteIDs)
	}
	if len(got.Totals30) != TotalsDays || got.Totals30[0].DayKey != "2026-11-01" {
		t.Fatalf("totals30 = %+v", got.Totals30)
	}
	for _, total := range got.Totals30 {
		if total.M != nil || total.Classification != nil {
			t.Fatalf("empty total = %+v, want nulls", total)
		}
	}
}

func TestRoutePairsSamplesWithDistanceIgnoringHROnlySamples(t *testing.T) {
	day := health.Day(2026, time.November, 30)
	start := at(day, 9, 0)
	end := at(day, 9, 7)
	pauseEnd := at(day, 9, 6)
	workouts := []Workout{{
		ID:        "act_interleaved",
		StartedAt: start,
		EndedAt:   end,
		Pauses:    []health.Pause{{StartedAt: at(day, 9, 5), EndedAt: &pauseEnd}},
		Samples: []Sample{
			{TS: at(day, 9, 0), DistanceM: new(0)},
			{TS: at(day, 9, 1)},
			{TS: at(day, 9, 2), DistanceM: new(90)},
			{TS: at(day, 9, 3)},
			{TS: at(day, 9, 4), DistanceM: new(150)},
			{TS: at(day, 9, 5)},
			{TS: at(day, 9, 6), DistanceM: new(180)},
		},
	}}
	got := Compute(day, nil, workouts)
	if got.TotalM == nil || *got.TotalM != 165 {
		t.Fatalf("totalM = %v, want 165 (180 minus 15 paused)", got.TotalM)
	}
	if len(got.Hourly) != 1 || got.Hourly[0] != (Hour{Hour: 9, RouteM: 165}) {
		t.Fatalf("hourly = %+v, want hour 9 with 165 route metres", got.Hourly)
	}
	if len(got.RouteIDs) != 1 || got.RouteIDs[0] != "act_interleaved" {
		t.Fatalf("routeIds = %v", got.RouteIDs)
	}
}

func TestPausedStretchAddsNoRouteMetres(t *testing.T) {
	day := health.Day(2026, time.November, 30)
	start := at(day, 12, 0)
	end := at(day, 14, 0)
	pauseEnd := at(day, 14, 0)
	workouts := []Workout{{
		ID:        "act_pause",
		StartedAt: start,
		EndedAt:   end,
		Pauses:    []health.Pause{{StartedAt: at(day, 13, 0), EndedAt: &pauseEnd}},
		Samples: []Sample{
			{TS: start, DistanceM: new(0)},
			{TS: end, DistanceM: new(120)},
		},
	}}
	got := Compute(day, nil, workouts)
	if got.TotalM == nil || *got.TotalM != 60 {
		t.Fatalf("totalM = %v, want 60 (paused hour dropped)", got.TotalM)
	}
	if len(got.Hourly) != 1 || got.Hourly[0].Hour != 12 || got.Hourly[0].RouteM != 60 || got.Hourly[0].StrapM != 0 {
		t.Fatalf("hourly = %+v, want only hour 12 with 60 route metres", got.Hourly)
	}
}

func TestPausedStretchWithOpenEndRunsToWorkoutEnd(t *testing.T) {
	day := health.Day(2026, time.November, 30)
	start := at(day, 12, 0)
	workouts := []Workout{{
		ID:        "act_open",
		StartedAt: start,
		EndedAt:   at(day, 14, 0),
		Pauses:    []health.Pause{{StartedAt: at(day, 13, 0)}},
		Samples: []Sample{
			{TS: start, DistanceM: new(0)},
			{TS: at(day, 14, 0), DistanceM: new(120)},
		},
	}}
	got := Compute(day, nil, workouts)
	if got.TotalM == nil || *got.TotalM != 60 || len(got.Hourly) != 1 || got.Hourly[0].Hour != 12 || got.Hourly[0].RouteM != 60 {
		t.Fatalf("day = %+v hourly=%+v, want hour 12 with 60", got.TotalM, got.Hourly)
	}
}

func TestCoveredMinuteSuppressesStrapEvenWithoutGPS(t *testing.T) {
	day := health.Day(2026, time.November, 30)
	start := at(day, 9, 0)
	workouts := []Workout{{
		ID:        "act_nogps",
		StartedAt: start,
		EndedAt:   at(day, 9, 3),
	}}
	minutes := []Minute{
		{At: at(day, 9, 0), DistanceCm: 150},
		{At: at(day, 9, 3), DistanceCm: 250},
	}
	got := Compute(day, minutes, workouts)
	if got.TotalM == nil || *got.TotalM != 2.5 {
		t.Fatalf("totalM = %v, want 2.5 from uncovered minute only", got.TotalM)
	}
	if len(got.Hourly) != 1 || got.Hourly[0] != (Hour{Hour: 9, RouteM: 0, StrapM: 2.5}) {
		t.Fatalf("hourly = %+v", got.Hourly)
	}
	if len(got.RouteIDs) != 0 {
		t.Fatalf("routeIds = %v, want none", got.RouteIDs)
	}
}

func TestClassificationEdgesAndNullBand(t *testing.T) {
	day := health.Day(2026, time.November, 30)
	dayStart := health.DayOf(day)
	plain := func(values map[int]int) []Minute {
		minutes := make([]Minute, 0, len(values))
		for offset, metres := range values {
			d := dayStart.AddDate(0, 0, -(TotalsDays-1)+offset)
			minutes = append(minutes, Minute{At: at(d, 12, 0), DistanceCm: metres * 100})
		}
		return minutes
	}
	all := func(value int) map[int]int {
		values := make(map[int]int, TotalsDays)
		for i := range TotalsDays {
			values[i] = value
		}
		return values
	}
	values := all(100)
	values[TotalsDays-1] = 99
	got := Compute(day, plain(values), nil)
	last := got.Totals30[TotalsDays-1]
	if last.Classification == nil || *last.Classification != ClassShort {
		t.Fatalf("99 vs 100 band = %v, want short", last.Classification)
	}
	values = all(100)
	got = Compute(day, plain(values), nil)
	last = got.Totals30[TotalsDays-1]
	if last.Classification == nil || *last.Classification != ClassUsual {
		t.Fatalf("100 vs 100 band = %v, want usual", last.Classification)
	}
	values = all(100)
	values[TotalsDays-1] = 101
	got = Compute(day, plain(values), nil)
	last = got.Totals30[TotalsDays-1]
	if last.Classification == nil || *last.Classification != ClassLong {
		t.Fatalf("101 vs 100 band = %v, want long", last.Classification)
	}

	thin := make(map[int]int, 13)
	for i := range 13 {
		thin[i] = 100
	}
	got = Compute(day, plain(thin), nil)
	for _, total := range got.Totals30 {
		if total.Classification != nil {
			t.Fatalf("thin band classification = %v, want nil", total.Classification)
		}
	}

	withHole := all(100)
	delete(withHole, TotalsDays-1)
	got = Compute(day, plain(withHole), nil)
	if got.TotalM != nil {
		t.Fatalf("empty requested day totalM = %v", got.TotalM)
	}
	last = got.Totals30[TotalsDays-1]
	if last.M != nil || last.Classification != nil {
		t.Fatalf("empty requested day total = %+v, want nulls", last)
	}
	if got.Totals30[0].Classification == nil || *got.Totals30[0].Classification != ClassUsual {
		t.Fatalf("recorded day classification = %v, want usual", got.Totals30[0].Classification)
	}
}

func TestRouteSegmentSplitsAcrossMinutesAndHours(t *testing.T) {
	day := health.Day(2026, time.November, 30)
	start := at(day, 10, 59)
	end := at(day, 11, 1)
	workouts := []Workout{{
		ID:        "act_split",
		StartedAt: start,
		EndedAt:   end,
		Samples: []Sample{
			{TS: start, DistanceM: new(100)},
			{TS: end, DistanceM: new(220)},
		},
	}}
	got := Compute(day, nil, workouts)
	if got.TotalM == nil || *got.TotalM != 120 {
		t.Fatalf("totalM = %v, want 120", got.TotalM)
	}
	if len(got.Hourly) != 2 || got.Hourly[0] != (Hour{Hour: 10, RouteM: 60}) ||
		got.Hourly[1] != (Hour{Hour: 11, RouteM: 60}) {
		t.Fatalf("hourly = %+v", got.Hourly)
	}
}

func TestDuplicateMinuteOrZeroDistanceStillCountsAsServed(t *testing.T) {
	day := health.Day(2026, time.November, 30)
	got := Compute(day, []Minute{{At: at(day, 8, 0), DistanceCm: 0}}, nil)
	if got.TotalM == nil || *got.TotalM != 0 {
		t.Fatalf("totalM = %v, want recorded zero", got.TotalM)
	}
	if len(got.Hourly) != 1 || got.Hourly[0] != (Hour{Hour: 8}) {
		t.Fatalf("hourly = %+v, want hour 8 with zeros", got.Hourly)
	}
}
