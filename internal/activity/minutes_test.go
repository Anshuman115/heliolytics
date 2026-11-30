package activity

import (
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func TestMinutesOfJoinsActivityHeartRateByInstant(t *testing.T) {
	start := time.Date(2026, 6, 22, 2, 28, 0, 0, time.UTC)
	steps := []health.StepSample{
		{At: start, Steps: 40},
		{At: start.Add(time.Minute), Steps: 0},
		{At: start.Add(2 * time.Minute), Steps: 55},
	}
	hr := []health.HeartRateSample{
		{At: start.In(health.IST), Source: health.TypeActivity, BPM: 90},
		{At: start.Add(time.Minute), Source: health.TypeContinuousHR, BPM: 70},
		{At: start.Add(2*time.Minute + time.Second), Source: health.TypeActivity, BPM: 80},
	}

	minutes := MinutesOf(steps, hr)
	if len(minutes) != len(steps) {
		t.Fatalf("minutes=%d want %d", len(minutes), len(steps))
	}
	for i, minute := range minutes {
		if !minute.At.Equal(steps[i].At) || minute.Steps != steps[i].Steps {
			t.Fatalf("minute %d=%+v does not follow step sample %+v", i, minute, steps[i])
		}
	}
	if minutes[0].HR == nil || *minutes[0].HR != 90 {
		t.Fatalf("minute 0 hr=%s want 90", describePointer(minutes[0].HR))
	}
	if minutes[1].HR != nil {
		t.Fatalf("minute 1 hr=%s want none: wrong source", describePointer(minutes[1].HR))
	}
	if minutes[2].HR != nil {
		t.Fatalf("minute 2 hr=%s want none: different instant", describePointer(minutes[2].HR))
	}
}
