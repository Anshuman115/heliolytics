package api

import (
	"net/url"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/middleware"
)

func TestYearTrendSparseWeeksAndLeapDay(t *testing.T) {
	from := health.Day(2024, 2, 12)
	to := health.Day(2024, 3, 3)
	values := map[string]float64{
		"2024-02-29": 60,
		"2024-02-21": 50,
	}
	readiness := map[string]float64{
		"2024-02-29": 80,
		"2024-02-28": 60,
		"2024-02-21": 50,
		"2024-02-13": 20,
	}
	lookup := func(values map[string]float64) func(string) *float64 {
		return func(key string) *float64 {
			if value, ok := values[key]; ok {
				return &value
			}
			return nil
		}
	}
	points, counts := buildYearTrend(from, to, lookup(values), lookup(readiness))
	if len(points) != 3 {
		t.Fatalf("points = %d, want 3", len(points))
	}
	if points[0].WeekStart != "2024-02-26" || points[0].Avg == nil || *points[0].Avg != 60 ||
		points[0].DaysWithData != 1 {
		t.Fatalf("leap week = %+v", points[0])
	}
	if points[1].WeekStart != "2024-02-19" || points[1].Avg == nil || *points[1].Avg != 50 ||
		points[1].DaysWithData != 1 {
		t.Fatalf("second week = %+v", points[1])
	}
	if points[2].WeekStart != "2024-02-12" || points[2].Avg != nil || points[2].DaysWithData != 0 {
		t.Fatalf("empty week = %+v", points[2])
	}
	if counts != (yearTrendCounts{Good: 1, Fair: 1, Low: 1}) {
		t.Fatalf("counts = %+v", counts)
	}
}

func TestYearTrendCountsAreWeeks(t *testing.T) {
	from := health.Day(2026, 12, 7)
	to := health.Day(2026, 12, 13)
	readiness := map[string]float64{
		"2026-12-07": 80,
		"2026-12-08": 80,
		"2026-12-09": 80,
	}
	lookup := func(key string) *float64 {
		if value, ok := readiness[key]; ok {
			return &value
		}
		return nil
	}
	_, counts := buildYearTrend(from, to, lookup, lookup)
	if counts != (yearTrendCounts{Good: 1}) {
		t.Fatalf("counts = %+v, want one good week", counts)
	}
}

func TestCompareDayState(t *testing.T) {
	low, high := new(float64(40)), new(float64(60))
	cases := []struct {
		name        string
		a, b        *float64
		lowA, highA *float64
		lowB, highB *float64
		want        string
		wantNil     bool
	}{
		{name: "both above", a: new(float64(70)), b: new(float64(80)), lowA: low, highA: high, lowB: low, highB: high, want: "together"},
		{name: "both below", a: new(float64(30)), b: new(float64(20)), lowA: low, highA: high, lowB: low, highB: high, want: "together"},
		{name: "opposite sides", a: new(float64(30)), b: new(float64(80)), lowA: low, highA: high, lowB: low, highB: high, want: "apart"},
		{name: "one inside", a: new(float64(50)), b: new(float64(80)), lowA: low, highA: high, lowB: low, highB: high, want: "mixed"},
		{name: "both inside", a: new(float64(50)), b: new(float64(55)), lowA: low, highA: high, lowB: low, highB: high, want: "mixed"},
		{name: "band edge is inside", a: new(float64(60)), b: new(float64(61)), lowA: low, highA: high, lowB: low, highB: high, want: "mixed"},
		{name: "missing a", b: new(float64(80)), lowA: low, highA: high, lowB: low, highB: high, wantNil: true},
		{name: "missing b", a: new(float64(80)), lowA: low, highA: high, lowB: low, highB: high, wantNil: true},
		{name: "missing band", a: new(float64(80)), b: new(float64(80)), lowB: low, highB: high, wantNil: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := compareDayState(tc.a, tc.lowA, tc.highA, tc.b, tc.lowB, tc.highB)
			if tc.wantNil {
				if got != nil {
					t.Fatalf("state = %q, want nil", *got)
				}
				return
			}
			if got == nil || *got != tc.want {
				t.Fatalf("state = %v, want %q", got, tc.want)
			}
		})
	}
}

func TestYearTrendEnd(t *testing.T) {
	today := health.Day(2026, 12, 18)
	tests := []struct {
		name  string
		query string
		want  string
		fails bool
	}{
		{"absent is today", "range=year", "2026-12-18", false},
		{"today", "to=2026-12-18", "2026-12-18", false},
		{"past day", "to=2025-02-28", "2025-02-28", false},
		{"future day", "to=2026-12-19", "", true},
		{"empty", "to=", "", true},
		{"malformed", "to=2026-13-01", "", true},
		{"not a date", "to=yesterday", "", true},
		{"repeated", "to=2026-12-01&to=2026-12-01", "", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			query, err := url.ParseQuery(tc.query)
			if err != nil {
				t.Fatal(err)
			}
			got, failure := yearTrendEnd(query, today)
			if tc.fails {
				if failure == nil || failure.Code != middleware.CodeInvalidDate {
					t.Fatalf("yearTrendEnd(%q) = %s, %v, want invalid_date", tc.query, formatDay(got), failure)
				}
				return
			}
			if failure != nil || formatDay(got) != tc.want {
				t.Fatalf("yearTrendEnd(%q) = %s, %v, want %s", tc.query, formatDay(got), failure, tc.want)
			}
		})
	}
}

func TestYearTrendLabel(t *testing.T) {
	today := health.Day(2026, 12, 18)
	if got := yearTrendLabel(today, today); got != "Last 12 months" {
		t.Fatalf("current label = %q", got)
	}
	if got := yearTrendLabel(health.Day(2025, 12, 21), today); got != "12 months to 2025-12-21" {
		t.Fatalf("past label = %q", got)
	}
}

func TestYearTrendWeekStartsOverlapRange(t *testing.T) {
	today := health.Day(2026, 12, 17)
	currentMonday := mondayWeekStart(today)
	from, to := yearTrendBounds(today)
	wantFrom := currentMonday.AddDate(0, 0, -51*7)
	if formatDay(to) != "2026-12-17" || from.Weekday() != time.Monday ||
		formatDay(from) != formatDay(wantFrom) {
		t.Fatalf("bounds = %s..%s, want %s..2026-12-17", formatDay(from), formatDay(to), formatDay(wantFrom))
	}
	weeks := yearTrendWeekStarts(from, to)
	if len(weeks) != 52 {
		t.Fatalf("weeks = %d, want 52", len(weeks))
	}
	if formatDay(weeks[0]) != formatDay(currentMonday) || formatDay(weeks[51]) != formatDay(from) {
		t.Fatalf("weeks[0]=%s weeks[51]=%s", formatDay(weeks[0]), formatDay(weeks[51]))
	}
}
