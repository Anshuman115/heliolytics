package health

import (
	"fmt"
	"testing"
)

func TestCircularMedianMinuteAcrossMidnight(t *testing.T) {
	cases := []struct {
		name    string
		minutes []int
		want    int
		wantOK  bool
	}{
		{"empty", nil, 0, false},
		{"single", []int{23*60 + 10}, 23*60 + 10, true},
		{"23:55 and 00:05 are 10 minutes apart", []int{23*60 + 55, 0*60 + 5}, 0, true},
		{"around midnight", []int{23*60 + 50, 23*60 + 55, 0*60 + 5}, 23*60 + 55, true},
		{"tie picks the earliest", []int{0*60 + 15, 0*60 + 5}, 0*60 + 5, true},
		{"wake times", []int{6*60 + 40, 6*60 + 45, 6*60 + 50}, 6*60 + 45, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := CircularMedianMinute(tc.minutes)
			if ok != tc.wantOK || got != tc.want {
				t.Fatalf("CircularMedianMinute(%v) = (%d, %v), want (%d, %v)",
					tc.minutes, got, ok, tc.want, tc.wantOK)
			}
		})
	}
	if dist := circularMinuteDistance(23*60+55, 0*60+5); dist != 10 {
		t.Fatalf("23:55 to 00:05 distance = %d, want 10", dist)
	}
}

func TestRegularityPairScoreMatchesAndBand(t *testing.T) {
	day := func(known, matches int) ([]RegularityState, []RegularityState) {
		previous := make([]RegularityState, 100)
		current := make([]RegularityState, 100)
		for i := range known {
			previous[i] = RegularityAwake
			current[i] = RegularityAwake
			if i >= matches {
				current[i] = RegularityAsleep
			}
		}
		return previous, current
	}
	cases := []struct {
		name    string
		known   int
		matches int
		want    *int
		band    string
	}{
		{"85 of 100 matching gives 70 regular", 100, 85, new(70), RegularityRegular},
		{"75 of 100 matching gives 50 fair", 100, 75, new(50), RegularityFair},
		{"60 of 100 matching gives 20 irregular", 100, 60, new(20), RegularityIrregular},
		{"under half clamps to zero", 100, 40, new(0), RegularityIrregular},
		{"round half up", 16, 13, new(63), RegularityFair},
		{"gaps are skipped", 10, 8, new(60), RegularityFair},
		{"no paired minutes", 0, 0, nil, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			previous, current := day(tc.known, tc.matches)
			got := RegularityPairScore(previous, current)
			if !intPtrEqual(got, tc.want) {
				t.Fatalf("score = %s, want %s", intPtrText(got), intPtrText(tc.want))
			}
			if tc.want != nil && RegularityBand(*got) != tc.band {
				t.Fatalf("band(%d) = %q, want %q", *got, RegularityBand(*got), tc.band)
			}
		})
	}
	if got := RegularityPairScore(nil, make([]RegularityState, 10)); got != nil {
		t.Fatalf("nil day score = %d, want nil", *got)
	}
	unknown := make([]RegularityState, 100)
	got := RegularityPairScore(unknown, unknown)
	if got != nil {
		t.Fatalf("unknown day score = %d, want nil", *got)
	}
}

func TestRegularityIndexPoolsConsecutiveDays(t *testing.T) {
	matching := make([]RegularityState, 100)
	mismatchTen := make([]RegularityState, 100)
	for i := range matching {
		matching[i] = RegularityAsleep
		mismatchTen[i] = RegularityAsleep
		if i < 10 {
			mismatchTen[i] = RegularityAwake
		}
	}
	if got := RegularityIndex([][]RegularityState{matching, matching}); !intPtrEqual(got, new(100)) {
		t.Fatalf("all matching index = %s, want 100", intPtrText(got))
	}
	if got := RegularityIndex([][]RegularityState{matching, mismatchTen}); !intPtrEqual(got, new(80)) {
		t.Fatalf("90 of 100 matching index = %s, want 80", intPtrText(got))
	}
	if got := RegularityIndex(nil); got != nil {
		t.Fatalf("empty index = %d, want nil", *got)
	}
	if got := RegularityIndex([][]RegularityState{matching}); got != nil {
		t.Fatalf("single day index = %d, want nil", *got)
	}
}

func TestRegularityBandThresholds(t *testing.T) {
	cases := []struct {
		index int
		want  string
	}{
		{100, RegularityRegular},
		{70, RegularityRegular},
		{69, RegularityFair},
		{50, RegularityFair},
		{49, RegularityIrregular},
		{0, RegularityIrregular},
	}
	for _, tc := range cases {
		if got := RegularityBand(tc.index); got != tc.want {
			t.Fatalf("band(%d) = %q, want %q", tc.index, got, tc.want)
		}
	}
}

func intPtrEqual(a, b *int) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func intPtrText(value *int) string {
	if value == nil {
		return "nil"
	}
	return fmt.Sprintf("%d", *value)
}
