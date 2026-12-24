package store

import (
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func TestServedActivityDurationLeavesOutPauses(t *testing.T) {
	start := time.Date(2026, 12, 6, 4, 0, 0, 0, time.UTC)
	cases := []struct {
		name     string
		from, to int
		pauses   string
		want     int
	}{
		{"no pauses stored", 0, 40, "", 2400},
		{"empty list", 0, 40, `[]`, 2400},
		{"one pause", 0, 40, `[{"startedAt":"2026-12-06T04:10:00Z","endedAt":"2026-12-06T04:20:00Z"}]`, 1800},
		{"trim cuts through the pause", 15, 40, `[{"startedAt":"2026-12-06T04:10:00Z","endedAt":"2026-12-06T04:20:00Z"}]`, 1200},
		{"pause trimmed away", 20, 40, `[{"startedAt":"2026-12-06T04:10:00Z","endedAt":"2026-12-06T04:20:00Z"}]`, 1200},
		{"open pause runs to the served end", 0, 30, `[{"startedAt":"2026-12-06T04:20:00Z"}]`, 1200},
		{"overlapping pauses count once", 0, 40, `[{"startedAt":"2026-12-06T04:10:00Z","endedAt":"2026-12-06T04:20:00Z"},
			{"startedAt":"2026-12-06T04:15:00Z","endedAt":"2026-12-06T04:25:00Z"}]`, 1500},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			activity := ServedActivity{
				Row: health.ActivityRow{
					StartedAt: start.Add(time.Duration(tc.from) * time.Minute),
					EndedAt:   start.Add(time.Duration(tc.to) * time.Minute),
				},
				Pauses: []byte(tc.pauses),
			}
			got, err := activity.DurationSec()
			if err != nil || got != tc.want {
				t.Fatalf("DurationSec = %d, %v, want %d", got, err, tc.want)
			}
		})
	}
}

func TestStrapDurationIsActiveTimeWithinTheServedSpan(t *testing.T) {
	start := time.Date(2026, 12, 6, 4, 0, 0, 0, time.UTC)
	for name, tc := range map[string]struct {
		span time.Duration
		want int
	}{
		"paused":                   {287 * time.Second, 133},
		"trimmed under the active": {100 * time.Second, 100},
	} {
		t.Run(name, func(t *testing.T) {
			served := ServedActivity{Row: health.ActivityRow{
				StartedAt: start, EndedAt: start.Add(tc.span), ExerciseDurationS: new(133),
			}}
			got, err := served.DurationSec()
			if err != nil || got != tc.want {
				t.Fatalf("DurationSec = %d, %v, want %d", got, err, tc.want)
			}
		})
	}
}
