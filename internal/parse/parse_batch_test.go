package parse

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func TestParseBlobsRejectsOnlyTheFailingType(t *testing.T) {
	at := time.Date(2026, 7, 26, 0, 0, 0, 0, time.UTC)
	batch, err := ParseBlobs(Catalog{}, map[string][]byte{
		health.TypeRespiration: scalarRecord(at.Unix(), 22, 15, 8),
		health.TypeHRV:         {0x01, 0x02, 0x03},
	}, catalogWindow())
	if err != nil {
		t.Fatalf("parse blobs: %v", err)
	}

	respiration := batch.Types[health.TypeRespiration]
	if respiration.Status != statusAccepted || respiration.Rows != 1 || len(batch.Observations.Resp) != 1 {
		t.Fatalf("0x38 = %+v rows=%d, want one accepted row", respiration, len(batch.Observations.Resp))
	}

	hrv := batch.Types[health.TypeHRV]
	if hrv.Status != StatusRejected || hrv.Rows != 0 || hrv.Dropped != 0 {
		t.Fatalf("0x49 = %+v, want rejected with no rows", hrv)
	}
	if len(hrv.Warnings) != 1 {
		t.Fatalf("0x49 warnings = %v, want one failure warning", hrv.Warnings)
	}
	warning := hrv.Warnings[0]
	if got, want := warning.String(), "type_rejected key=0x49 reason=invalid_framing offset=0"; got != want {
		t.Fatalf("0x49 warning = %q, want %q", got, want)
	}
	if len(batch.Observations.HRV) != 0 {
		t.Fatalf("0x49 produced %d rows", len(batch.Observations.HRV))
	}
}

func TestParseBlobsCountOverflowLeavesNoRowsForItsKey(t *testing.T) {
	at := time.Date(2026, 7, 26, 0, 0, 0, 0, time.UTC)
	complete := hrFrame(at.Unix(), 80, 81)
	overflow := hrFrame(at.Add(time.Hour).Unix(), 82)
	overflow[4] = 9 // declares nine samples, one follows
	batch, err := ParseBlobs(activityCatalog("2026-07-26T05:30:00"), map[string][]byte{
		health.TypeContinuousHR: append(complete, overflow...),
		health.TypeActivity:     activityMinute(5, 60),
	}, catalogWindow())
	if err != nil {
		t.Fatalf("parse blobs: %v", err)
	}
	result := batch.Types[health.TypeContinuousHR]
	if want := "type_rejected key=0x46 reason=count_overflow offset=10"; result.Status != StatusRejected ||
		len(result.Warnings) != 1 || result.Warnings[0].String() != want {
		t.Fatalf("0x46 = %+v, want rejected with %q", result, want)
	}
	if len(batch.Observations.HeartRate) != 1 || batch.Observations.HeartRate[0].Source != health.TypeActivity {
		t.Fatalf("HR rows = %+v, want only the 0x01 sibling", batch.Observations.HeartRate)
	}
	if sibling := batch.Types[health.TypeActivity]; sibling.Status != statusAccepted {
		t.Fatalf("0x01 = %+v, want accepted", sibling)
	}
}

func TestParseBlobsRejectsAStrayTailOnEveryFramingKind(t *testing.T) {
	roundStart := "2026-07-26T05:30:00"
	catalog := Catalog{Chunked: []catalogEntry{{Code: health.TypeTemperature, RoundStart: roundStart}}}
	tests := []struct {
		code   string
		raw    []byte
		offset int
	}{
		{health.TypeTemperature, make([]byte, temperatureStride+1), temperatureStride},                                        // minute
		{health.TypeSleep, make([]byte, sleepRecordSize+1), sleepRecordSize},                                                  // fixed
		{health.TypeSpO2Sleep, append([]byte{headeredRoundVersion}, make([]byte, spo2SleepStride+1)...), 1 + spo2SleepStride}, // versioned
	}
	for _, test := range tests {
		batch, err := ParseBlobs(catalog, map[string][]byte{test.code: test.raw}, catalogWindow())
		if err != nil {
			t.Fatalf("%s: %v", test.code, err)
		}
		result := batch.Types[test.code]
		want := fmt.Sprintf("type_rejected key=%s reason=invalid_framing offset=%d", test.code, test.offset)
		if result.Status != StatusRejected || len(result.Warnings) != 1 || result.Warnings[0].String() != want {
			t.Fatalf("%s = %+v, want rejected with %q", test.code, result, want)
		}
	}
}

func TestParseBlobsKeepsAnUnsupportedVersionRaw(t *testing.T) {
	batch, err := ParseBlobs(Catalog{}, map[string][]byte{health.TypeWorkout: {1, 2, 3, 4}}, catalogWindow())
	if err != nil {
		t.Fatalf("parse blobs: %v", err)
	}
	result := batch.Types[health.TypeWorkout]
	if result.Status != StatusRawOnly || result.Rows != 0 {
		t.Fatalf("0x05 = %+v, want raw_only", result)
	}
}

func TestParseBlobsRejectsABadCatalogWholesale(t *testing.T) {
	catalog := Catalog{Chunked: []catalogEntry{{Code: health.TypeActivity, RoundStart: "not a time"}}}
	_, err := ParseBlobs(catalog, map[string][]byte{
		health.TypeRespiration: scalarRecord(1, 22, 15, 8),
		health.TypeActivity:    activityMinute(5, 60),
	}, catalogWindow())
	var parseErr *ParseError
	if !errors.As(err, &parseErr) || parseErr.Code != ErrCodeInvalidCatalog {
		t.Fatalf("error = %v, want invalid_catalog for the whole request", err)
	}
}

func TestParseBlobsAcceptsRawOnlySleepBreathing(t *testing.T) {
	batch, err := ParseBlobs(Catalog{}, map[string][]byte{
		health.TypeSpO2Sleep: fixtureBytes(t, health.TypeSpO2Sleep),
	}, loadFixtureWindow(t))
	if err != nil {
		t.Fatalf("parse 0x26: %v", err)
	}
	result, ok := batch.Types[health.TypeSpO2Sleep]
	if !ok {
		t.Fatal("0x26 has no type result")
	}
	if result.Status != StatusRawOnly || result.Rows != 0 || result.ProcessedThrough != nil {
		t.Fatalf("0x26 result = %+v, want raw_only with no watermark", result)
	}
	if len(batch.Observations.SpO2) != 0 {
		t.Fatalf("0x26 produced %d SpO2 rows", len(batch.Observations.SpO2))
	}
	if len(batch.Types) != 1 {
		t.Fatalf("types = %v, want only 0x26", batch.Types)
	}
}

func TestParseBlobsIgnoresEmptyAndUnknownParts(t *testing.T) {
	batch, err := ParseBlobs(loadFixtureCatalog(t), map[string][]byte{
		health.TypeActivity: nil,
		"0x77":              []byte{1, 2, 3},
	}, loadFixtureWindow(t))
	if err != nil {
		t.Fatalf("parse blobs: %v", err)
	}
	if len(batch.Types) != 0 {
		t.Fatalf("types = %v, want no results for empty or unknown parts", batch.Types)
	}
	if batch.Types == nil {
		t.Fatal("Types must be non-nil for consumers")
	}
}

func TestParseBlobsPlausibilityBoundsAreInclusive(t *testing.T) {
	now := time.Date(2026, 7, 26, 12, 0, 0, 0, time.UTC)
	window := Window{Now: now}
	floor := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)

	raw := append(hrFrame(floor.Add(-time.Second).Unix(), 80), hrFrame(floor.Unix(), 81)...)
	raw = append(raw, hrFrame(now.Add(120*time.Second).Unix(), 82)...)
	raw = append(raw, hrFrame(now.Add(121*time.Second).Unix(), 83)...)

	batch, err := ParseBlobs(Catalog{}, map[string][]byte{health.TypeContinuousHR: raw}, window)
	if err != nil {
		t.Fatalf("parse blobs: %v", err)
	}
	rows := batch.Observations.HeartRate
	if len(rows) != 4 {
		t.Fatalf("HR rows = %d, want all four retained", len(rows))
	}
	for i, want := range []struct {
		bpm     int
		flagged bool
	}{{80, true}, {81, false}, {82, false}, {83, true}} {
		if rows[i].BPM != want.bpm || rows[i].OutOfRange != want.flagged {
			t.Fatalf("row %d = %+v, want bpm %d flagged %v", i, rows[i], want.bpm, want.flagged)
		}
	}
	result := batch.Types[health.TypeContinuousHR]
	if result.Rows != 2 || result.Flagged != 2 || result.Dropped != 0 {
		t.Fatalf("result = %+v, want 2 eligible, 2 flagged, none dropped", result)
	}
	if want := now.Add(120 * time.Second); result.ProcessedThrough == nil || !result.ProcessedThrough.Equal(want) {
		t.Fatalf("through = %v, want %s", result.ProcessedThrough, want)
	}
}

func TestActivityMinutesUseThePerMinuteRule(t *testing.T) {
	now := time.Date(2026, 7, 26, 12, 0, 0, 0, time.UTC)
	window := Window{Now: now}

	t.Run("blank minute is dropped", func(t *testing.T) {
		raw := append(activityMinute(5, 60), blankActivityMinuteBytes()...)
		raw = append(raw, activityMinute(7, 61)...)
		batch, err := ParseBlobs(activityCatalog("2026-07-26T17:20:00"), map[string][]byte{
			health.TypeActivity: raw,
		}, window)
		if err != nil {
			t.Fatalf("parse 0x01: %v", err)
		}
		if len(batch.Observations.HeartRate) != 2 || len(batch.Observations.Steps) != 2 {
			t.Fatalf("HR/step rows = %d/%d, want the two written minutes",
				len(batch.Observations.HeartRate), len(batch.Observations.Steps))
		}
		if result := batch.Types[health.TypeActivity]; result.Dropped != 2 {
			t.Fatalf("dropped = %d, want the blank minute counted once per row", result.Dropped)
		}
	})

	t.Run("record before the floor is kept flagged", func(t *testing.T) {
		raw := append(activityMinute(5, 60), activityMinute(7, 61)...)
		batch, err := ParseBlobs(activityCatalog("2023-12-31T23:59:00"), map[string][]byte{
			health.TypeActivity: raw,
		}, window)
		if err != nil {
			t.Fatalf("parse 0x01: %v", err)
		}
		if len(batch.Observations.HeartRate) != 2 || len(batch.Observations.Steps) != 2 {
			t.Fatalf("rows = %d/%d, want both minutes retained",
				len(batch.Observations.HeartRate), len(batch.Observations.Steps))
		}
		for _, row := range batch.Observations.HeartRate {
			if !row.OutOfRange {
				t.Fatalf("HR %+v before 2024-01-01 must be flagged", row)
			}
		}
		for _, row := range batch.Observations.Steps {
			if !row.OutOfRange {
				t.Fatalf("steps %+v before 2024-01-01 must be flagged", row)
			}
		}
		result := batch.Types[health.TypeActivity]
		if result.Rows != 0 || result.Flagged != 4 || result.Dropped != 0 || result.ProcessedThrough != nil {
			t.Fatalf("result = %+v, want 4 flagged, no eligible rows and no progress", result)
		}
	})

	t.Run("record far in the future is kept", func(t *testing.T) {
		raw := activityMinute(5, 60)
		batch, err := ParseBlobs(activityCatalog("2026-07-26T17:50:00"), map[string][]byte{
			health.TypeActivity: raw,
		}, window)
		if err != nil {
			t.Fatalf("parse 0x01: %v", err)
		}
		if len(batch.Observations.HeartRate) != 1 || len(batch.Observations.Steps) != 1 {
			t.Fatalf("rows = %d/%d, want the future minute",
				len(batch.Observations.HeartRate), len(batch.Observations.Steps))
		}
	})

	t.Run("payload ends at the first blank minute ahead of the clock", func(t *testing.T) {
		var raw []byte
		for i := range 11 {
			raw = append(raw, activityMinute(byte(i), byte(60+i))...)
		}
		raw = append(raw, blankActivityMinuteBytes()...)
		raw = append(raw, activityMinute(9, 70)...)
		batch, err := ParseBlobs(activityCatalog("2026-07-26T17:20:00"), map[string][]byte{
			health.TypeActivity: raw,
		}, window)
		if err != nil {
			t.Fatalf("parse 0x01: %v", err)
		}
		if len(batch.Observations.HeartRate) != 11 {
			t.Fatalf("HR rows = %d, want the eleven minutes before the blank", len(batch.Observations.HeartRate))
		}
		for _, row := range batch.Observations.HeartRate {
			if row.At.After(now) {
				t.Fatalf("HR row at %s survived the cut", formatFixtureTime(row.At))
			}
		}
	})
}

func blankActivityMinuteBytes() []byte {
	return []byte{0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF}
}

func TestParseBlobsRejectsInvalidWindow(t *testing.T) {
	_, err := ParseBlobs(Catalog{}, map[string][]byte{}, Window{})
	var parseErr *ParseError
	if !errors.As(err, &parseErr) || parseErr.Code != ErrCodeInvalidWindow {
		t.Fatalf("error = %v, want invalid_window", err)
	}
}
