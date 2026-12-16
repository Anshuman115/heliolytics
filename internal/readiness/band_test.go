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
		{33, readiness.BandLow},
		{34, readiness.BandFair},
		{66, readiness.BandFair},
		{67, readiness.BandGood},
		{100, readiness.BandGood},
	}
	for _, tc := range tests {
		if got := readiness.Band(tc.score); got != tc.want {
			t.Errorf("Band(%d) = %q, want %q", tc.score, got, tc.want)
		}
	}
}
