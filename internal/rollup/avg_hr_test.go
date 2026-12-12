package rollup

import (
	"testing"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func TestMeanDayHeartRateIgnoresSnapshotSource(t *testing.T) {
	rows := []health.HeartRateSample{
		{At: at(9, 0), Source: health.TypeActivity, BPM: 60},
		{At: at(9, 1), Source: health.TypeActivity, BPM: 80},
	}
	got := meanDayHeartRate(rows)
	if got == nil || *got != 70 {
		t.Fatalf("mean = %v, want 70", got)
	}
}

func TestMeanDayHeartRateIsUnrounded(t *testing.T) {
	rows := []health.HeartRateSample{
		{At: at(9, 0), Source: health.TypeActivity, BPM: 60},
		{At: at(9, 1), Source: "0x01", BPM: 61},
	}
	got := meanDayHeartRate(rows)
	if got == nil || *got != 60.5 {
		t.Fatalf("mean = %v, want 60.5", got)
	}
}
