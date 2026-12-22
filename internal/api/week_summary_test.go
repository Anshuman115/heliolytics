package api

import (
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store"
)

func TestMaxHRForDayAndRestingHRMedian(t *testing.T) {
	day := health.Day(2026, time.June, 1)
	birth := health.Day(1986, time.June, 1)
	profileMax := store.Profile{MaxHR: new(160), BirthDate: &birth}
	if got := health.MaxHRForDay(day, profileMax.MaxHR, profileMax.BirthDate); got == nil || *got != 160 {
		t.Fatalf("profile max = %v, want 160", got)
	}
	profileAge := store.Profile{BirthDate: &birth}
	if got := health.MaxHRForDay(day, profileAge.MaxHR, profileAge.BirthDate); got == nil || *got != 208-0.7*40 {
		t.Fatalf("age max = %v, want 180", got)
	}
	if got := health.MaxHRForDay(day, nil, nil); got != nil {
		t.Fatalf("missing profile max = %v, want nil", got)
	}
	futureBirth := health.Day(2027, time.January, 1)
	if got := health.MaxHRForDay(day, nil, &futureBirth); got != nil {
		t.Fatalf("future birth max = %v, want nil", got)
	}

	rows := []store.DailyHRValue{
		{Day: day.AddDate(0, 0, -91), BPM: 99},
		{Day: day.AddDate(0, 0, -90), BPM: 50},
		{Day: day.AddDate(0, 0, -2), BPM: 60},
		{Day: day.AddDate(0, 0, -1), BPM: 70},
		{Day: day, BPM: 99},
	}
	if got := health.RestingHRMedian(rows, nil, day); got == nil || *got != 60 {
		t.Fatalf("resting HR median = %v, want 60 from [50 60 70]", got)
	}
	if got := health.RestingHRMedian(nil, nil, day); got != nil {
		t.Fatalf("empty resting HR = %v, want nil", got)
	}
}
