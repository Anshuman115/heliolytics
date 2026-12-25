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
		{59, readiness.VerdictRest},
		{60, readiness.VerdictEasy},
		{74, readiness.VerdictEasy},
		{75, readiness.VerdictTrain},
		{87, readiness.VerdictTrain},
		{88, readiness.VerdictPush},
		{100, readiness.VerdictPush},
	}
	for _, tc := range tests {
		if got := readiness.Verdict(tc.score); got != tc.want {
			t.Errorf("Verdict(%d) = %q, want %q", tc.score, got, tc.want)
		}
	}
}
