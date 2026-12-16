package wear

import (
	"reflect"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

var day = time.Date(2026, time.December, 6, 0, 0, 0, 0, health.IST)

func minute(clock string, raw byte) health.WearMinute {
	at, err := time.Parse("15:04", clock)
	if err != nil {
		panic(err)
	}
	return health.WearMinute{
		At:       day.Add(time.Duration(at.Hour())*time.Hour + time.Duration(at.Minute())*time.Minute),
		Raw:      raw,
		OffWrist: (raw&15) == 3 || (raw&15) == 6 || raw == 0x7E,
	}
}

// run returns n consecutive minutes of one first byte from clock.
func run(clock string, n int, raw byte) []health.WearMinute {
	start, err := time.Parse("15:04", clock)
	if err != nil {
		panic(err)
	}
	out := make([]health.WearMinute, n)
	for i := range n {
		at := day.Add(time.Duration(start.Hour())*time.Hour + time.Duration(start.Minute()+i)*time.Minute)
		out[i] = health.WearMinute{At: at, Raw: raw, OffWrist: (raw&15) == 3 || (raw&15) == 6 || raw == 0x7E}
	}
	return out
}

func TestMinuteState(t *testing.T) {
	cases := []struct {
		raw  byte
		want State
	}{
		{0x76, StateCharging},
		{0x73, StateOff},
		{0x7E, StateOff},
		{0x63, StateOff},
		{0x66, StateOff},
		{0x70, StateWorn},
		{0x50, StateWorn},
		{0x60, StateWorn},
		{0x40, StateWorn},
	}
	for _, tc := range cases {
		if got := MinuteState(minute("06:40", tc.raw)); got != tc.want {
			t.Fatalf("0x%02X state = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestComputeMergesAdjacentMinutes(t *testing.T) {
	var minutes []health.WearMinute
	minutes = append(minutes, run("06:40", 330, 0x70)...) // 06:40-12:10 worn
	minutes = append(minutes, run("12:10", 50, 0x76)...)  // 12:10-13:00 charging
	minutes = append(minutes, run("13:00", 240, 0x73)...) // 13:00-17:00 off
	got := Compute(day, minutes)
	want := []Segment{
		{Start: "06:40", End: "12:10", State: StateWorn},
		{Start: "12:10", End: "13:00", State: StateCharging},
		{Start: "13:00", End: "17:00", State: StateOff},
	}
	if !reflect.DeepEqual(got.Segments, want) {
		t.Fatalf("segments = %+v, want %+v", got.Segments, want)
	}
	if got.WornMin == nil || *got.WornMin != 330 {
		t.Fatalf("wornMin = %v, want 330", got.WornMin)
	}
	if !got.Partial {
		t.Fatal("330 worn minutes is partial")
	}
	if got.ThresholdMin != 600 {
		t.Fatalf("thresholdMin = %d", got.ThresholdMin)
	}
}

func TestComputeGapBreaksSegmentWithoutFill(t *testing.T) {
	minutes := append(run("08:00", 2, 0x70), run("08:05", 2, 0x70)...) // 08:02-08:05 missing
	got := Compute(day, minutes)
	want := []Segment{
		{Start: "08:00", End: "08:02", State: StateWorn},
		{Start: "08:05", End: "08:07", State: StateWorn},
	}
	if !reflect.DeepEqual(got.Segments, want) {
		t.Fatalf("segments = %+v, want %+v", got.Segments, want)
	}
	if got.WornMin == nil || *got.WornMin != 4 {
		t.Fatalf("wornMin = %v, want 4", got.WornMin)
	}
}

func TestComputeStateChangeDoesNotMerge(t *testing.T) {
	minutes := append(run("09:00", 1, 0x70), run("09:01", 1, 0x76)...)
	got := Compute(day, minutes)
	if len(got.Segments) != 2 || got.Segments[0].State != StateWorn || got.Segments[1].State != StateCharging {
		t.Fatalf("segments = %+v", got.Segments)
	}
}

func TestComputeClipsAcrossMidnight(t *testing.T) {
	// A run from 23:58 to 00:02 spans two IST days; each day keeps its own half.
	next := day.AddDate(0, 0, 1)
	minutes := []health.WearMinute{
		{At: day.Add(23*time.Hour + 58*time.Minute), Raw: 0x70},
		{At: day.Add(23*time.Hour + 59*time.Minute), Raw: 0x70},
		{At: next, Raw: 0x70},
		{At: next.Add(time.Minute), Raw: 0x70},
	}
	got := Compute(day, minutes)
	want := []Segment{
		{Start: "23:58", End: "24:00", State: StateWorn},
	}
	if !reflect.DeepEqual(got.Segments, want) {
		t.Fatalf("segments = %+v, want %+v", got.Segments, want)
	}
	if got.WornMin == nil || *got.WornMin != 2 {
		t.Fatalf("wornMin = %v, want 2", got.WornMin)
	}
	nextDay := Compute(next, minutes)
	nextWant := []Segment{
		{Start: "00:00", End: "00:02", State: StateWorn},
	}
	if !reflect.DeepEqual(nextDay.Segments, nextWant) {
		t.Fatalf("next day segments = %+v, want %+v", nextDay.Segments, nextWant)
	}
}

func TestComputeEmptyDay(t *testing.T) {
	got := Compute(day, nil)
	if got.DayKey != "2026-12-06" || got.WornMin != nil || !got.Partial ||
		got.ThresholdMin != 600 || got.Segments == nil || len(got.Segments) != 0 {
		t.Fatalf("empty day = %+v", got)
	}
}

func TestComputeWornMinNullVersusZero(t *testing.T) {
	off := Compute(day, run("10:00", 5, 0x73))
	if off.WornMin == nil || *off.WornMin != 0 {
		t.Fatalf("all off wornMin = %v, want 0", off.WornMin)
	}
	if !off.Partial {
		t.Fatal("all off is partial")
	}
	charging := Compute(day, run("10:00", 5, 0x76))
	if charging.WornMin == nil || *charging.WornMin != 0 {
		t.Fatalf("all charging wornMin = %v, want 0", charging.WornMin)
	}
	if none := Compute(day, nil); none.WornMin != nil || !none.Partial {
		t.Fatalf("no usable wornMin = %v partial = %v, want null and true", none.WornMin, none.Partial)
	}
}

func TestComputeThresholdBoundary(t *testing.T) {
	if got := Compute(day, run("00:00", 600, 0x70)); got.Partial || got.WornMin == nil || *got.WornMin != 600 {
		t.Fatalf("600 worn minutes: wornMin = %v partial = %v, want 600 and false", got.WornMin, got.Partial)
	}
	if got := Compute(day, run("00:00", 599, 0x70)); !got.Partial {
		t.Fatal("599 worn minutes is partial")
	}
}
