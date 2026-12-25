package api

import (
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func testInt(v int) *int { return &v }

func TestRateAsleepBoundaries(t *testing.T) {
	cases := []struct {
		name  string
		value int
		need  *int
		want  *string
	}{
		{"on track", 462, testInt(480), new(sleepRatingOnTrack)},
		{"exact on track", 432, testInt(480), new(sleepRatingOnTrack)},
		{"exact holding back a little", 360, testInt(480), new(sleepRatingHoldingBackALittle)},
		{"below holding back", 359, testInt(480), new(sleepRatingHoldingBack)},
		{"zero need", 100, testInt(0), nil},
		{"missing need", 100, nil, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := rateAsleep(tc.value, tc.need)
			if (got == nil) != (tc.want == nil) || (got != nil && *got != *tc.want) {
				t.Fatalf("rateAsleep(%d, %v) = %v, want %v", tc.value, tc.need, got, tc.want)
			}
		})
	}
}

func TestRateAwakeBoundaries(t *testing.T) {
	cases := []struct {
		value int
		want  string
	}{
		{0, "helping"},
		{18, "helping"},
		{19, "helping"},
		{20, "onTrack"},
		{30, "onTrack"},
		{31, "holdingBackALittle"},
		{45, "holdingBackALittle"},
		{46, "holdingBack"},
	}
	for _, tc := range cases {
		if got := rateAwake(tc.value); got == nil || *got != tc.want {
			t.Fatalf("rateAwake(%d) = %v, want %q", tc.value, got, tc.want)
		}
	}
}

func TestAwakeAfterOnset(t *testing.T) {
	base := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	at := func(min int) time.Time { return base.Add(time.Duration(min) * time.Minute) }
	cases := []struct {
		name   string
		stages []health.SleepStagePoint
		want   *int
	}{
		{
			name:   "no stages",
			stages: nil,
			want:   nil,
		},
		{
			name:   "wake only",
			stages: []health.SleepStagePoint{{Start: at(0), End: at(30), Type: 7}},
			want:   nil,
		},
		{
			name: "wake before and after onset",
			stages: []health.SleepStagePoint{
				{Start: at(0), End: at(10), Type: 7},
				{Start: at(10), End: at(40), Type: 4},
				{Start: at(40), End: at(52), Type: 7},
				{Start: at(52), End: at(90), Type: 5},
				{Start: at(90), End: at(96), Type: 7},
			},
			want: testInt(18),
		},
		{
			name: "rem counts as asleep",
			stages: []health.SleepStagePoint{
				{Start: at(0), End: at(30), Type: 8},
				{Start: at(30), End: at(35), Type: 7},
			},
			want: testInt(5),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := awakeAfterOnset(tc.stages)
			if (got == nil) != (tc.want == nil) || (got != nil && *got != *tc.want) {
				t.Fatalf("awakeAfterOnset = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSleepScoreOfBandsRatingsAndUnscored(t *testing.T) {
	base := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	at := func(min int) time.Time { return base.Add(time.Duration(min) * time.Minute) }
	stages := []health.SleepStagePoint{
		{Start: at(0), End: at(462), Type: 4},
		{Start: at(462), End: at(480), Type: 7},
	}
	cases := []struct {
		name       string
		score      *int
		totalMins  int
		wantScore  *int
		wantBand   *string
		wantAsleep string
		wantAwake  string
	}{
		{"good", testInt(81), 462, testInt(81), new("good"), "onTrack", "helping"},
		{"good low", testInt(67), 462, testInt(67), new("good"), "onTrack", "helping"},
		{"fair top", testInt(66), 462, testInt(66), new("fair"), "onTrack", "helping"},
		{"fair low", testInt(34), 462, testInt(34), new("fair"), "onTrack", "helping"},
		{"low", testInt(33), 462, testInt(33), new("low"), "onTrack", "helping"},
		{"unscored", nil, 462, nil, nil, "onTrack", "helping"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			row := &health.SleepRow{TotalMins: tc.totalMins, Score: tc.score, Stages: stages}
			got := sleepScoreOf("2026-12-06", row, testInt(480))
			if got.DayKey != "2026-12-06" {
				t.Fatalf("dayKey = %q", got.DayKey)
			}
			if (got.Score == nil) != (tc.wantScore == nil) || (got.Score != nil && *got.Score != *tc.wantScore) {
				t.Fatalf("score = %v, want %v", got.Score, tc.wantScore)
			}
			if (got.Band == nil) != (tc.wantBand == nil) || (got.Band != nil && *got.Band != *tc.wantBand) {
				t.Fatalf("band = %v, want %v", got.Band, tc.wantBand)
			}
			if len(got.Factors) != 2 || got.Factors[0].Key != "asleep" || got.Factors[1].Key != "awakeAfterOnset" {
				t.Fatalf("factors = %+v", got.Factors)
			}
			if got.Factors[0].Rating == nil || *got.Factors[0].Rating != tc.wantAsleep ||
				got.Factors[1].Rating == nil || *got.Factors[1].Rating != tc.wantAwake {
				t.Fatalf("ratings = %+v", got.Factors)
			}
			if got.Thresholds.OnTrackPct != 90 || got.Thresholds.HoldingBackPct != 75 ||
				got.Thresholds.Awake.HelpingMaxMin != 20 || got.Thresholds.Awake.OnTrackMaxMin != 30 ||
				got.Thresholds.Awake.HoldingBackMaxMin != 45 {
				t.Fatalf("thresholds = %+v", got.Thresholds)
			}
		})
	}
	empty := sleepScoreOf("2026-12-06", nil, testInt(480))
	if empty.Score != nil || empty.Band != nil || len(empty.Factors) != 2 ||
		empty.Factors[0].Value != nil || empty.Factors[0].Rating != nil ||
		empty.Factors[1].Value != nil || empty.Factors[1].Rating != nil {
		t.Fatalf("empty score = %+v", empty)
	}
}
