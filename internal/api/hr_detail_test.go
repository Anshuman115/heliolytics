package api

import (
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store"
)

func TestSelectHRPointsPrefersHighestSourcePerSecond(t *testing.T) {
	at := time.Date(2026, 6, 20, 4, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		rows []health.HeartRateSample
		want []hrReading
	}{
		{
			name: "57 beats 4C and 55",
			rows: []health.HeartRateSample{
				{At: at, BPM: 55, Source: "0x55"},
				{At: at, BPM: 44, Source: "0x4C"},
				{At: at, BPM: 57, Source: "0x57"},
			},
			want: []hrReading{{BPM: 57, SampledAt: "2026-06-20T04:00:00Z", Source: "0x57"}},
		},
		{
			name: "4C beats 55",
			rows: []health.HeartRateSample{
				{At: at, BPM: 55, Source: "0x55"},
				{At: at, BPM: 44, Source: "0x4C"},
			},
			want: []hrReading{{BPM: 44, SampledAt: "2026-06-20T04:00:00Z", Source: "0x4C"}},
		},
		{
			name: "a lower-priority source alone is kept",
			rows: []health.HeartRateSample{{At: at, BPM: 55, Source: "0x55"}},
			want: []hrReading{{BPM: 55, SampledAt: "2026-06-20T04:00:00Z", Source: "0x55"}},
		},
		{
			name: "02 is a spot, never continuous",
			rows: []health.HeartRateSample{{At: at, BPM: 72, Source: "0x02"}},
			want: []hrReading{},
		},
		{
			name: "gaps stay gaps and order is by second",
			rows: []health.HeartRateSample{
				{At: at.Add(2 * time.Second), BPM: 90, Source: "0x57"},
				{At: at, BPM: 80, Source: "0x57"},
			},
			want: []hrReading{
				{BPM: 80, SampledAt: "2026-06-20T04:00:00Z", Source: "0x57"},
				{BPM: 90, SampledAt: "2026-06-20T04:00:02Z", Source: "0x57"},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := selectHRPoints(tc.rows)
			if len(got) != len(tc.want) {
				t.Fatalf("points = %+v, want %+v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("point %d = %+v, want %+v", i, got[i], tc.want[i])
				}
			}
		})
	}
}

func TestWindowExtremesEmptyAndFilled(t *testing.T) {
	maxBPM, minBPM := windowExtremes(nil)
	if maxBPM != nil || minBPM != nil {
		t.Fatalf("empty window extrema = %v, %v; want nil, nil", maxBPM, minBPM)
	}
	points := []hrReading{{BPM: 88}, {BPM: 131}, {BPM: 97}}
	maxBPM, minBPM = windowExtremes(points)
	if maxBPM == nil || minBPM == nil || *maxBPM != 131 || *minBPM != 88 {
		t.Fatalf("extrema = %v, %v; want 131, 88", maxBPM, minBPM)
	}
}

func TestLatestReadingFallsBackToMinutes(t *testing.T) {
	at := time.Date(2026, 6, 20, 9, 2, 0, 0, time.UTC)
	if got := latestReading(nil, nil); got != nil {
		t.Fatalf("no continuous and no minutes = %+v, want nil", got)
	}
	minutes := []store.HeartRateMinuteMean{
		{MinuteAt: at.Add(-time.Minute), Source: "0x01", BPM: 60},
		{MinuteAt: at, Source: "0x01", BPM: 64},
	}
	if got := latestReading(nil, minutes); got == nil || got.BPM != 64 || got.SampledAt != "2026-06-20T09:02:00Z" || got.Source != "0x01" {
		t.Fatalf("minute fallback = %+v", got)
	}
	latest := &health.HeartRateSample{At: at, BPM: 78, Source: "0x57"}
	if got := latestReading(latest, minutes); got == nil || got.BPM != 78 || got.Source != "0x57" {
		t.Fatalf("continuous latest = %+v", got)
	}
}

func TestSummarizeMinutes(t *testing.T) {
	if got := summarizeMinutes(nil); got != nil {
		t.Fatalf("no minutes = %+v, want nil", got)
	}
	got := summarizeMinutes([]store.HeartRateMinuteMean{
		{BPM: 60}, {BPM: 90}, {BPM: 75},
	})
	if got == nil || got.AvgBPM != 75 || got.MinBPM != 60 || got.MaxBPM != 90 || got.PointCount != 3 {
		t.Fatalf("summary = %+v, want avg 75, min 60, max 90, count 3", got)
	}
}
