package journal

import (
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func TestCleanTag(t *testing.T) {
	cases := []struct {
		raw, want string
		ok        bool
	}{
		{"late_meal", "late_meal", true},
		{" Alcohol ", "alcohol", true},
		{"Late meal", "late_meal", true},
		{"late-caffeine", "late_caffeine", true},
		{"late  meal", "late_meal", true},
		{"late meals", "late meals", true},
		{"Late Night-Out 2", "late night-out 2", true},
		{"Evening   walk", "evening walk", true},
		{"ÉTÉ", "été", true},
		{"चाय", "चाय", true},
		{strings.Repeat("é", 24), strings.Repeat("é", 24), true},
		{strings.Repeat("é", 25), "", false},
		{"", "", false},
		{"   ", "", false},
		{"own_tag", "", false},
		{"beer!", "", false},
		{"beer 🍺", "", false},
		{"two\nlines", "", false},
		{"nul\x00", "", false},
	}
	for _, tc := range cases {
		if got, ok := CleanTag(tc.raw); got != tc.want || ok != tc.ok {
			t.Errorf("CleanTag(%q) = %q, %v, want %q, %v", tc.raw, got, ok, tc.want, tc.ok)
		}
	}
}

func TestCleanTagsDropsRepeatsBeforeTheLimit(t *testing.T) {
	eight := []string{"a", "b", "c", "d", "e", "f", "g", "h"}
	if got, ok := CleanTags(append([]string{"A"}, eight...)); !ok || !slices.Equal(got, eight) {
		t.Fatalf("eight with a repeat = %v, %v", got, ok)
	}
	if _, ok := CleanTags(append([]string{"i"}, eight...)); ok {
		t.Fatal("nine tags were accepted")
	}
}

func TestCleanText(t *testing.T) {
	if got, ok := CleanText("  late dinner\nbeer "); !ok || got != "late dinner\nbeer" {
		t.Fatalf("text = %q, %v", got, ok)
	}
	if _, ok := CleanText(strings.Repeat("ß", 500)); !ok {
		t.Fatal("500 characters were refused")
	}
	for _, raw := range []string{strings.Repeat("ß", 501), "a\x00b"} {
		if _, ok := CleanText(raw); ok {
			t.Fatalf("%.10q was accepted", raw)
		}
	}
}

func day(t *testing.T, key string) time.Time {
	t.Helper()
	out, err := health.ParseDay(key)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestWindow(t *testing.T) {
	today := day(t, "2026-12-26")
	from, to := Window(day(t, "2026-12-01"), today)
	if !from.Equal(day(t, "2026-12-01")) || !to.Equal(today) {
		t.Fatalf("short window = %v to %v", from, to)
	}
	from, _ = Window(day(t, "2025-01-01"), today)
	if days := int(today.Sub(from)/(24*time.Hour)) + 1; days != WindowDays {
		t.Fatalf("long window = %d days", days)
	}
}

// TestEffectsAcrossAMonthEnd tags 28 November to 2 December. Their nights are
// the sleep days 29 November to 3 December.
func TestEffectsAcrossAMonthEnd(t *testing.T) {
	tags := map[string][]string{}
	for _, key := range []string{"2026-11-28", "2026-11-29", "2026-11-30", "2026-12-01", "2026-12-02"} {
		tags[key] = []string{"alcohol"}
	}
	hrv := Metric{ID: "hrv", Unit: "ms", Nights: map[string]float64{
		// Before the window and the first tagged day itself: neither is "with".
		"2026-11-23": 900,
		"2026-11-28": 50,
		"2026-11-29": 40, "2026-11-30": 41, "2026-12-01": 42, "2026-12-02": 43, "2026-12-03": 45,
		"2026-12-04": 51, "2026-12-05": 52, "2026-12-06": 53, "2026-12-07": 55,
	}}
	effects, waiting := Effects(day(t, "2026-11-27"), day(t, "2026-12-10"), tags, []Metric{hrv})
	// with: 211/5, other: 261/5. Missing nights count on neither side.
	if len(effects) != 1 || len(waiting) != 0 {
		t.Fatalf("effects = %+v waiting = %+v", effects, waiting)
	}
	got := effects[0]
	if got.Tag != "alcohol" || got.WithNights != 5 || got.OtherNights != 5 || len(got.Metrics) != 1 {
		t.Fatalf("effect = %+v", got)
	}
	if d := got.Metrics[0]; math.Abs(d.With-42.2) > 1e-9 || math.Abs(d.Other-52.2) > 1e-9 || d.Metric != "hrv" || d.Unit != "ms" {
		t.Fatalf("difference = %+v", d)
	}
}

func TestEffectsNeedFiveNightsOnEachSide(t *testing.T) {
	from := day(t, "2026-12-01")
	// tagged days come first, then plain days; each metric has a value for
	// every night but the ones it skips.
	build := func(tagged, plain, skip int) (map[string][]string, Metric, time.Time) {
		tags, nights := map[string][]string{}, map[string]float64{}
		for i := range tagged + plain {
			at := from.AddDate(0, 0, i)
			if i < tagged {
				tags[at.Format(health.DateLayout)] = []string{"travel"}
			}
			if i >= skip {
				nights[at.AddDate(0, 0, 1).Format(health.DateLayout)] = 60
			}
		}
		return tags, Metric{ID: "restingHr", Unit: "bpm", Nights: nights}, from.AddDate(0, 0, tagged+plain-1)
	}
	cases := []struct {
		name                string
		tagged, plain, skip int
		waiting             int // -1 for a comparison
	}{
		{"five and five", 5, 5, 0, -1},
		{"four tagged", 4, 9, 0, 4},
		{"four others", 9, 4, 0, 4},
		{"five tagged, one night missing", 5, 5, 1, 4},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tags, metric, to := build(tc.tagged, tc.plain, tc.skip)
			effects, waiting := Effects(from, to, tags, []Metric{metric})
			if tc.waiting < 0 {
				if len(effects) != 1 || len(waiting) != 0 {
					t.Fatalf("effects = %+v waiting = %+v", effects, waiting)
				}
				return
			}
			if want := []Waiting{{Tag: "travel", Nights: tc.waiting}}; len(effects) != 0 || !reflect.DeepEqual(waiting, want) {
				t.Fatalf("effects = %+v waiting = %+v, want %+v", effects, waiting, want)
			}
		})
	}
}

func TestEffectsLeaveOutAShortMetric(t *testing.T) {
	from := day(t, "2026-12-01")
	tags := map[string][]string{}
	full, short := Metric{ID: "hrv", Nights: map[string]float64{}}, Metric{ID: "readiness", Nights: map[string]float64{}}
	for i := range 10 {
		night := from.AddDate(0, 0, i+1).Format(health.DateLayout)
		full.Nights[night] = float64(i)
		if i != 0 {
			short.Nights[night] = 70
		}
		if i < 5 {
			tags[from.AddDate(0, 0, i).Format(health.DateLayout)] = []string{"ill"}
		}
	}
	effects, waiting := Effects(from, from.AddDate(0, 0, 9), tags, []Metric{full, short})
	if len(effects) != 1 || len(waiting) != 0 || len(effects[0].Metrics) != 1 || effects[0].Metrics[0].Metric != "hrv" {
		t.Fatalf("effects = %+v waiting = %+v, want only hrv", effects, waiting)
	}
}

func TestEffectsATagOnTodayHasNoNight(t *testing.T) {
	today := day(t, "2026-12-26")
	tags := map[string][]string{"2026-12-26": {"alcohol"}}
	effects, waiting := Effects(today, today, tags, []Metric{{ID: "hrv", Nights: map[string]float64{"2026-12-26": 50}}})
	if want := []Waiting{{Tag: "alcohol", Nights: 0}}; len(effects) != 0 || !reflect.DeepEqual(waiting, want) {
		t.Fatalf("effects = %+v waiting = %+v", effects, waiting)
	}
}
