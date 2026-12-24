package activitydetail

import (
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func TestKcal(t *testing.T) {
	start := time.Date(2026, 12, 6, 4, 0, 0, 0, time.UTC)
	at := func(sec int) time.Time { return start.Add(time.Duration(sec) * time.Second) }
	everySecond := func(n, bpm int) []Sample {
		out := make([]Sample, n)
		for i := range out {
			out[i] = Sample{At: at(i), BPM: bpm}
		}
		return out
	}
	halfPaused := []health.Pause{{StartedAt: at(300), EndedAt: new(at(600))}}
	cases := []struct {
		name    string
		samples []Sample
		pauses  []health.Pause
		end     int
		age     int
		sex     string
		want    *int
	}{
		// The app's own test vector: one minute at 140 bpm, 70 kg, 30, male.
		{"app vector", everySecond(60, 140), nil, 60, 30, "male", new(13)},
		{"ten minutes", everySecond(600, 140), nil, 600, 30, "male", new(127)},
		{"half of it paused", everySecond(600, 140), halfPaused, 600, 30, "male", new(64)},
		{"female", everySecond(600, 140), nil, 600, 30, "female", new(85)},
		{"a gap counts five seconds", []Sample{{At: at(0), BPM: 140}, {At: at(3600), BPM: 140}}, nil, 7200, 30, "male", new(2)},
		{"low heart rate never goes negative", everySecond(60, 40), nil, 60, 30, "male", new(0)},
		{"no samples", nil, nil, 60, 30, "male", nil},
		{"sex unknown", everySecond(60, 140), nil, 60, 30, "", nil},
		{"age out of range", everySecond(60, 140), nil, 60, 9, "male", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Kcal(tc.samples, tc.pauses, at(tc.end), 70, tc.age, tc.sex)
			if (got == nil) != (tc.want == nil) || (got != nil && *got != *tc.want) {
				t.Fatalf("Kcal = %v, want %v", deref(got), deref(tc.want))
			}
		})
	}
}

func deref(v *int) any {
	if v == nil {
		return nil
	}
	return *v
}
