package health

import (
	"testing"
	"time"
)

func TestParseSleepSessionID(t *testing.T) {
	unixStart := time.Unix(1796490000, 0).UTC()
	day := Day(2026, 12, 5)
	row := SleepRow{
		DayKey:    Day(2026, 12, 6),
		StartedAt: time.Date(2026, 12, 5, 23, 45, 12, 0, time.UTC),
	}
	roundTripID := SleepSessionID(row, true)

	cases := []struct {
		name      string
		id        string
		wantOK    bool
		wantDay   time.Time
		wantNap   bool
		wantStart time.Time
	}{
		{"valid main", "s20261205m1796490000", true, day, false, unixStart},
		{"valid nap", "s20261205n1796490000", true, day, true, unixStart},
		{"round trip", roundTripID, true, DayOf(row.DayKey), true, row.StartedAt},
		{"empty", "", false, time.Time{}, false, time.Time{}},
		{"wrong prefix", "x20261205m1796490000", false, time.Time{}, false, time.Time{}},
		{"bad date", "s20261305m1796490000", false, time.Time{}, false, time.Time{}},
		{"bad kind letter", "s20261205x1796490000", false, time.Time{}, false, time.Time{}},
		{"non-numeric seconds", "s20261205m17964900x0", false, time.Time{}, false, time.Time{}},
		{"trailing junk", "s20261205m1796490000z", false, time.Time{}, false, time.Time{}},
		{"missing seconds", "s20261205m", false, time.Time{}, false, time.Time{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotDay, gotNap, gotStart, gotOK := ParseSleepSessionID(tc.id)
			if gotOK != tc.wantOK {
				t.Fatalf("ok = %v, want %v", gotOK, tc.wantOK)
			}
			if !gotDay.Equal(tc.wantDay) || gotNap != tc.wantNap || !gotStart.Equal(tc.wantStart) {
				t.Fatalf("got (%v, %v, %v), want (%v, %v, %v)",
					gotDay, gotNap, gotStart, tc.wantDay, tc.wantNap, tc.wantStart)
			}
		})
	}
}
