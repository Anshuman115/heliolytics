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

func TestEligibleAndFlaggedAtOneInstantAreBothRetained(t *testing.T) {
	at := time.Date(2026, 7, 26, 1, 0, 0, 0, time.UTC)
	for name, samples := range map[string][2]byte{
		"valid then flagged": {80, 251},
		"flagged then valid": {251, 80},
	} {
		t.Run(name, func(t *testing.T) {
			raw := append(hrFrame(at.Unix(), samples[0]), hrFrame(at.Unix(), samples[1])...)
			rows, result, err := parseContinuousHR(raw, hrWindow(at))
			if err != nil {
				t.Fatalf("parse 0x46: %v", err)
			}
			if len(rows) != 2 || rows[0].OutOfRange || rows[0].BPM != 80 || !rows[1].OutOfRange || rows[1].BPM != 251 {
				t.Fatalf("rows = %+v, want eligible 80 then flagged 251 at one instant", rows)
			}
			if result.Rows != 1 || result.Flagged != 1 || result.Dropped != 0 {
				t.Fatalf("result = %+v, want 1 eligible and 1 flagged", result)
			}
		})
	}
}

func TestLaterEligibleWinsAndLastFlaggedWins(t *testing.T) {
	at := time.Date(2026, 7, 26, 1, 0, 0, 0, time.UTC)
	raw := append(hrFrame(at.Unix(), 70), hrFrame(at.Unix(), 251)...)
	raw = append(raw, hrFrame(at.Unix(), 90)...)
	raw = append(raw, hrFrame(at.Unix(), 10)...)
	rows, result, err := parseContinuousHR(raw, hrWindow(at))
	if err != nil {
		t.Fatalf("parse 0x46: %v", err)
	}
	if len(rows) != 2 || rows[0].BPM != 90 || rows[0].OutOfRange || rows[1].BPM != 10 || !rows[1].OutOfRange {
		t.Fatalf("rows = %+v, want eligible 90 and last flagged 10", rows)
	}
	if result.Rows != 1 || result.Flagged != 1 {
		t.Fatalf("result = %+v, want one eligible and one flagged", result)
	}
}

func TestFlaggedOnlyTypeDoesNotAdvanceProcessedThrough(t *testing.T) {
	at := time.Date(2026, 7, 26, 1, 0, 0, 0, time.UTC)
	rows, result, err := parseContinuousHR(hrFrame(at.Unix(), 24, 251), hrWindow(at))
	if err != nil {
		t.Fatalf("parse 0x46: %v", err)
	}
	if len(rows) != 2 || result.Rows != 0 || result.Flagged != 2 || result.ProcessedThrough != nil {
		t.Fatalf("rows=%d result=%+v, want two flagged rows and no progress", len(rows), result)
	}
}

func TestMergedHeartRateKeepsEligibleBeforeFlaggedPerSource(t *testing.T) {
	at := time.Date(2026, 7, 26, 1, 0, 0, 0, time.UTC)
	raw01 := activityMinute(1, 251)
	frame := hrFrame(at.Unix(), 100)
	batch, err := ParseBlobs(activityCatalog("2026-07-26T06:30:00"), map[string][]byte{
		health.TypeActivity: raw01, health.TypeContinuousHR: frame,
	}, Window{Now: at})
	if err != nil {
		t.Fatalf("parse blobs: %v", err)
	}
	rows := batch.Observations.HeartRate
	if len(rows) != 2 || rows[0].Source != health.TypeActivity || !rows[0].OutOfRange ||
		rows[1].Source != health.TypeContinuousHR || rows[1].OutOfRange {
		t.Fatalf("rows = %+v, want a flagged 0x01 row and an eligible 0x46 row", rows)
	}
}
