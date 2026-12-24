package fitness

import (
	"math"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func near(t *testing.T, name string, got, want, tolerance float64) {
	t.Helper()
	if math.Abs(got-want) > tolerance {
		t.Fatalf("%s = %v, want %v", name, got, want)
	}
}

func TestProfileWorkedExample(t *testing.T) {
	anchor := health.Day(2026, time.January, 12)
	var nights []Night
	for i, bpm := range []float64{61, 57, 58, 60, 56, 58, 59} {
		nights = append(nights, Night{Morning: anchor.AddDate(0, 0, i-6), BPM: bpm})
	}
	bpm, used := RecentRestingHR(anchor, nights)
	if bpm != 58 || used != 7 {
		t.Fatalf("resting = %v from %d nights", bpm, used)
	}
	value := ProfileVO2(35, "male", 75, 175, bpm, "mid")
	near(t, "profile VO2", value, 46.18857, 0.000005)
	if low, high := ProfileRange(value); low != 41 || high != 51 {
		t.Fatalf("range = %d-%d", low, high)
	}
	if low, high := FitnessAge(value, "male"); low != 20 || high != 35 {
		t.Fatalf("fitness age = %d-%d", low, high)
	}
	if band := CutsFor(35, "male").Band(value); band != 2 {
		t.Fatalf("band = %d, want P50 to P70", band)
	}
	near(t, "mid to high", ProfileVO2(35, "male", 75, 175, bpm, "high")-value, 4.445, 1e-9)
	near(t, "5 bpm", value-ProfileVO2(35, "male", 75, 175, bpm+5, "mid"), 0.525, 1e-9)
}

func TestBandEdges(t *testing.T) {
	cuts := CutsFor(35, "male")
	for value, want := range map[float64]int{33.4: 0, 33.5: 1, 39.7: 2, 46.4: 3, 55.4: 3, 55.5: 4} {
		if got := cuts.Band(value); got != want {
			t.Errorf("band of %v = %d, want %d", value, got, want)
		}
	}
	if CutsFor(20, "female") != women[0] || CutsFor(29, "female") != women[0] || CutsFor(79, "male") != men[5] {
		t.Fatal("wrong decade")
	}
}

func TestFitnessAgeIsClampedAtTheCurveEnds(t *testing.T) {
	for _, tc := range []struct {
		value     float64
		low, high int
	}{{70, 20, 35}, {10, 70, 80}, {39.7, 25, 45}} {
		if low, high := FitnessAge(tc.value, "male"); low != tc.low || high != tc.high {
			t.Errorf("fitness age of %v = %d-%d, want %d-%d", tc.value, low, high, tc.low, tc.high)
		}
	}
}

func TestRecentRestingHRWindow(t *testing.T) {
	anchor := health.Day(2026, time.January, 12)
	night := func(daysBefore int, bpm float64) Night {
		return Night{Morning: anchor.AddDate(0, 0, -daysBefore), BPM: bpm}
	}
	four := []Night{night(0, 50), night(1, 50), night(2, 50), night(13, 50)}
	if _, used := RecentRestingHR(anchor, four); used != 4 {
		t.Fatalf("four nights used %d", used)
	}
	if bpm, used := RecentRestingHR(anchor, append(four, night(14, 50))); bpm != 0 || used != 4 {
		t.Fatalf("a night 14 days old counted: %v from %d", bpm, used)
	}
	if bpm, used := RecentRestingHR(anchor, append(four, night(-1, 50))); bpm != 0 || used != 4 {
		t.Fatalf("a night after the anchor counted: %v from %d", bpm, used)
	}
	eight := []Night{night(8, 10), night(1, 51), night(2, 52), night(3, 53), night(4, 54), night(5, 55), night(6, 56), night(7, 57)}
	if bpm, used := RecentRestingHR(anchor, eight); bpm != 54 || used != 7 {
		t.Fatalf("eight nights = %v from %d, want 54 from the latest 7", bpm, used)
	}
	six := eight[2:]
	if bpm, used := RecentRestingHR(anchor, six); bpm != 54.5 || used != 6 {
		t.Fatalf("six nights = %v from %d", bpm, used)
	}
}

func TestEffectValues(t *testing.T) {
	start := time.Date(2026, 1, 10, 6, 0, 0, 0, time.UTC)
	at := func(d time.Duration) time.Time { return start.Add(d) }
	for _, tc := range []struct {
		name    string
		starts  []time.Time
		effects []Effect
		want    map[time.Time]float64
	}{
		{"an effect ending at the start is not its own", []time.Time{start}, []Effect{{start, 44}}, nil},
		{"an effect 12 hours later is", []time.Time{start}, []Effect{{at(12 * time.Hour), 44}}, map[time.Time]float64{start: 44}},
		{"a second more is not", []time.Time{start}, []Effect{{at(12*time.Hour + time.Second), 44}}, nil},
		{"the earliest effect wins", []time.Time{start}, []Effect{{at(2 * time.Hour), 50}, {at(time.Hour), 44}}, map[time.Time]float64{start: 44}},
		{"an earliest effect without a value gives none", []time.Time{start}, []Effect{{at(time.Hour), 0}, {at(2 * time.Hour), 50}}, nil},
		{"one effect is never two workouts", []time.Time{start, at(time.Hour)}, []Effect{{at(2 * time.Hour), 44}},
			map[time.Time]float64{at(time.Hour): 44}},
	} {
		got := EffectValues(tc.starts, tc.effects)
		if len(got) != len(tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
		for at, want := range tc.want {
			if got[at] != want {
				t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
			}
		}
	}
}
