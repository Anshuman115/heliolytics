package readiness_test

import (
	"testing"

	"github.com/Anshuman115/heliolytics/internal/readiness"
)

func TestVerdict(t *testing.T) {
	tests := []struct {
		score int
		want  string
	}{
		{0, readiness.VerdictRest},
		{33, readiness.VerdictRest},
		{34, readiness.VerdictEasy},
		{66, readiness.VerdictEasy},
		{67, readiness.VerdictTrain},
		{79, readiness.VerdictTrain},
		{80, readiness.VerdictPush},
		{100, readiness.VerdictPush},
	}
	for _, tc := range tests {
		if got := readiness.Verdict(tc.score); got != tc.want {
			t.Errorf("Verdict(%d) = %q, want %q", tc.score, got, tc.want)
		}
	}
}
