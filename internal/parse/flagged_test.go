package parse

import (
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func TestActivityHeartRateBoundariesAreFlaggedOrDropped(t *testing.T) {
	now := time.Date(2026, 7, 26, 12, 0, 0, 0, time.UTC)
	var raw []byte
	bpms := []byte{0, 1, 24, 25, 250, 251, 254, 0xFF}
	for _, bpm := range bpms {
		raw = append(raw, activityMinute(0, bpm)...)
	}
	batch, err := ParseBlobs(activityCatalog("2026-07-26T10:00:00"), map[string][]byte{health.TypeActivity: raw}, Window{Now: now})
	if err != nil {
		t.Fatalf("parse 0x01: %v", err)
	}
	// 0 and 0xff are missing markers and are discarded; everything else is kept.
	want := []struct {
		bpm     int
		flagged bool
	}{{1, true}, {24, true}, {25, false}, {250, false}, {251, true}, {254, true}}
	rows := batch.Observations.HeartRate
	if len(rows) != len(want) {
		t.Fatalf("HR rows = %+v, want %d retained", rows, len(want))
	}
	for i, w := range want {
		if rows[i].BPM != w.bpm || rows[i].OutOfRange != w.flagged {
			t.Errorf("HR row %d = %+v, want bpm %d flagged %v", i, rows[i], w.bpm, w.flagged)
		}
	}
	result := batch.Types[health.TypeActivity]
	// Steps: every minute carries a known zero, so eight eligible step rows.
	if result.Dropped != 2 || result.Flagged != 4 || result.Rows != 2+len(bpms) {
		t.Fatalf("result = %+v, want dropped 2, flagged 4, rows 2 HR + 8 steps", result)
	}
	if want := time.Date(2026, 7, 26, 4, 30, 0, 0, time.UTC).Add(7 * time.Minute); result.ProcessedThrough == nil ||
		!result.ProcessedThrough.Equal(want) {
		t.Fatalf("through = %v, want last step minute %s", result.ProcessedThrough, want)
	}
}

func TestActivityStepWireBoundaries(t *testing.T) {
	raw := append(activityMinute(0, 0xFF), activityMinute(254, 0xFF)...)
	raw = append(raw, activityMinute(0xFF, 0xFF)...)
	batch, err := ParseBlobs(activityCatalog("2026-07-26T10:00:00"), map[string][]byte{health.TypeActivity: raw},
		Window{Now: time.Date(2026, 7, 26, 12, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatalf("parse 0x01: %v", err)
	}
	steps := batch.Observations.Steps
	if len(steps) != 2 || steps[0].Steps != 0 || steps[1].Steps != 254 || steps[0].OutOfRange || steps[1].OutOfRange {
		t.Fatalf("steps = %+v, want eligible 0 and 254; 0xff is a missing marker", steps)
	}
	// 0xff HR on every minute is missing too: three dropped HR plus one dropped step.
	if result := batch.Types[health.TypeActivity]; result.Dropped != 4 || result.Flagged != 0 {
		t.Fatalf("result = %+v, want 4 dropped and nothing flagged", result)
	}
}

func TestStressBoundariesAreFlaggedNotDropped(t *testing.T) {
	catalog := Catalog{Chunked: []catalogEntry{{Code: health.TypeStress, RoundStart: "2026-07-25T23:59:00"}}}
	raw := []byte{0, 100, 101, 0xFF}
	batch, err := ParseBlobs(catalog, map[string][]byte{health.TypeStress: raw}, catalogWindow())
	if err != nil {
		t.Fatalf("parse 0x13: %v", err)
	}
	rows := batch.Observations.Stress
	for i, flagged := range []bool{false, false, true, true} {
		if rows[i].OutOfRange != flagged || rows[i].Stress != int(raw[i]) {
			t.Errorf("stress row %d = %+v, want flagged %v", i, rows[i], flagged)
		}
	}
	result := batch.Types[health.TypeStress]
	if result.Rows != 2 || result.Flagged != 2 || result.Dropped != 0 {
		t.Fatalf("result = %+v, want 2 eligible, 2 flagged", result)
	}
	if want := time.Date(2026, 7, 25, 18, 29, 0, 0, time.UTC).Add(time.Minute); !result.ProcessedThrough.Equal(want) {
		t.Fatalf("through = %v, want %s: flagged minutes never advance it", result.ProcessedThrough, want)
	}
}
