package activitydetail

import (
	"slices"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func TestFastestStretches(t *testing.T) {
	start := time.Date(2026, 12, 6, 4, 0, 0, 0, time.UTC)
	at := func(sec int) time.Time { return start.Add(time.Duration(sec) * time.Second) }
	sample := func(sec, metres int) TrackSample { return TrackSample{At: at(sec), DistanceM: &metres} }
	pauseEnd := at(700)
	tests := []struct {
		name    string
		samples []TrackSample
		pauses  []health.Pause
		end     int
		want    []time.Duration
	}{
		{name: "no samples", end: 100, want: []time.Duration{0, 0}},
		{name: "short of the length", samples: []TrackSample{sample(0, 0), sample(300, 999)}, end: 300,
			want: []time.Duration{0, 0}},
		{name: "sparse samples are interpolated", samples: []TrackSample{sample(0, 0), sample(600, 2000)}, end: 600,
			want: []time.Duration{300 * time.Second, 0}},
		{name: "fast middle", end: 3000, samples: []TrackSample{
			sample(0, 0), sample(600, 1000), sample(1800, 6000), sample(2400, 7000)},
			want: []time.Duration{240 * time.Second, 1200 * time.Second}},
		{name: "stretch ending on a sample", end: 700, samples: []TrackSample{
			sample(0, 0), sample(400, 500), sample(500, 1500)},
			want: []time.Duration{100 * time.Second, 0}},
		{name: "pause and the metres inside it are left out", end: 800,
			samples: []TrackSample{sample(0, 0), sample(100, 500), sample(200, 500), sample(600, 900), sample(800, 1400)},
			pauses:  []health.Pause{{StartedAt: at(100), EndedAt: &pauseEnd}},
			want:    []time.Duration{200 * time.Second, 0}},
		{name: "outside the bounds", end: 300, samples: []TrackSample{sample(0, 0), sample(300, 900), sample(301, 2000)},
			want: []time.Duration{0, 0}},
		{name: "a decreasing distance is ignored", end: 400, samples: []TrackSample{
			sample(0, 0), sample(100, 800), sample(200, 100), sample(300, 1000)},
			want: []time.Duration{300 * time.Second, 0}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := FastestStretches(tt.samples, tt.pauses, start, at(tt.end), 1000, 5000)
			if !slices.Equal(got, tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
}
