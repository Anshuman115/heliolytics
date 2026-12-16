package api

import (
	"testing"

	"github.com/Anshuman115/heliolytics/internal/readiness"
)

func TestContributorEffect(t *testing.T) {
	tests := []struct {
		name string
		comp string
		z    *float64
		want *string
	}{
		{"hrv helping boundary", readiness.NameHRV, new(0.5), new("helping")},
		{"hrv just below helping", readiness.NameHRV, new(0.499), new("normal")},
		{"hrv just above minus half", readiness.NameHRV, new(-0.499), new("normal")},
		{"hrv holding back a little boundary", readiness.NameHRV, new(-0.5), new("holdingBackALittle")},
		{"hrv just above minus one", readiness.NameHRV, new(-0.999), new("holdingBackALittle")},
		{"hrv holding back boundary", readiness.NameHRV, new(-1.0), new("holdingBack")},
		{"hrv normal at zero", readiness.NameHRV, new(0.0), new("normal")},
		{"hrv balance higher helps", readiness.NameHRVBalance, new(1.5), new("helping")},
		{"sleeping hr higher holds back", readiness.NameSleepingHR, new(0.5), new("holdingBackALittle")},
		{"sleeping hr lower helps", readiness.NameSleepingHR, new(-0.5), new("helping")},
		{"resp rate higher holds back", readiness.NameRespRate, new(1.0), new("holdingBack")},
		{"skin temp positive deviation is two-sided", readiness.NameSkinTemp, new(0.5), new("holdingBackALittle")},
		{"skin temp negative deviation is two-sided", readiness.NameSkinTemp, new(-0.5), new("holdingBackALittle")},
		{"skin temp near center is normal", readiness.NameSkinTemp, new(0.1), new("normal")},
		{"sleep has no mapped direction", readiness.NameSleep, new(1.0), nil},
		{"load has no mapped direction", readiness.NameLoad, new(-1.0), nil},
		{"unknown contributor", "unknown", new(1.0), nil},
		{"null z", readiness.NameHRV, nil, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := contributorEffect(tc.comp, tc.z)
			if !equalStringPtr(got, tc.want) {
				t.Fatalf("contributorEffect(%q, %v) = %v, want %v", tc.comp, tc.z, formatStringPtr(got), formatStringPtr(tc.want))
			}
		})
	}
}

func equalStringPtr(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func formatStringPtr(v *string) string {
	if v == nil {
		return "nil"
	}
	return *v
}
