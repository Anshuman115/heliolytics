package readiness_test

import (
	"testing"

	"github.com/Anshuman115/heliolytics/internal/readiness"
)

func TestBand(t *testing.T) {
	tests := []struct {
		score int
		want  string
	}{
		{0, readiness.BandLow},
		{59, readiness.BandLow},
		{60, readiness.BandFair},
		{74, readiness.BandFair},
		{75, readiness.BandGood},
		{100, readiness.BandGood},
	}
	for _, tc := range tests {
		if got := readiness.Band(tc.score); got != tc.want {
			t.Errorf("Band(%d) = %q, want %q", tc.score, got, tc.want)
		}
	}
}
