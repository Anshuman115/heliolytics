package health

import (
	"testing"
	"time"
)

func TestRestingHRMedianWindowAndServedFallback(t *testing.T) {
	day := Day(2026, time.June, 1)
	daily := []DailyHR{
		{Day: day.AddDate(0, 0, -91), BPM: 99},
		{Day: day.AddDate(0, 0, -90), BPM: 50},
		{Day: day.AddDate(0, 0, -2), BPM: 60},
		{Day: day.AddDate(0, 0, -1), BPM: 70},
		{Day: day, BPM: 99},
	}
	served := []DailyHR{
		{Day: day.AddDate(0, 0, -91), BPM: 99},
		{Day: day.AddDate(0, 0, -90), BPM: 90},
		{Day: day.AddDate(0, 0, -2), BPM: 82},
		{Day: day, BPM: 99},
	}
	if got := RestingHRMedian(daily, served, day); got == nil || *got != 60 {
		t.Fatalf("daily median = %v, want 60 from [50 60 70]", got)
	}
	if got := RestingHRMedian(nil, served, day); got == nil || *got != 86 {
		t.Fatalf("served fallback = %v, want 86 from [90 82]", got)
	}
	if got := RestingHRMedian(nil, nil, day); got != nil {
		t.Fatalf("empty resting HR = %v, want nil", got)
	}
}

func TestMaxHRForDayProfileAndAge(t *testing.T) {
	day := Day(2026, time.June, 1)
	birth := Day(1986, time.June, 1)
	profileMax := 160
	if got := MaxHRForDay(day, &profileMax, &birth); got == nil || *got != 160 {
		t.Fatalf("profile max = %v, want 160", got)
	}
	if got := MaxHRForDay(day, nil, &birth); got == nil || *got != 208-0.7*40 {
		t.Fatalf("age max = %v, want 180", got)
	}
	if got := MaxHRForDay(day, nil, nil); got != nil {
		t.Fatalf("missing profile max = %v, want nil", got)
	}
	futureBirth := Day(2027, time.January, 1)
	if got := MaxHRForDay(day, nil, &futureBirth); got != nil {
		t.Fatalf("future birth max = %v, want nil", got)
	}
}
