package parse

import (
	"reflect"
	"testing"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func TestStepSeriesMatchesZeppMinutes(t *testing.T) {
	batch, err := ParseBlobs(loadFixtureCatalog(t),
		map[string][]byte{health.TypeActivity: fixtureBytes(t, health.TypeActivity)}, loadFixtureWindow(t))
	if err != nil {
		t.Fatalf("parse 0x01: %v", err)
	}
	zepp := zeppSeries(t, "activity-minute.csv")
	nonzero := 0
	for _, row := range batch.Observations.Steps {
		if row.Steps == 0 {
			continue
		}
		nonzero++
		want, ok := zepp[row.At.Unix()]
		if !ok || want != row.Steps {
			t.Errorf("step minute %s = %d, Zepp %d (present=%t)",
				formatFixtureTime(row.At), row.Steps, want, ok)
		}
	}
	if nonzero != len(zepp) {
		t.Fatalf("nonzero step minutes = %d, Zepp rows = %d", nonzero, len(zepp))
	}
}

func TestStepSeriesIsDeterministic(t *testing.T) {
	catalog := loadFixtureCatalog(t)
	window := loadFixtureWindow(t)
	raw := fixtureBytes(t, health.TypeActivity)
	first, err := ParseBlobs(catalog, map[string][]byte{health.TypeActivity: raw}, window)
	if err != nil {
		t.Fatalf("parse 0x01: %v", err)
	}
	second, err := ParseBlobs(catalog, map[string][]byte{health.TypeActivity: raw}, window)
	if err != nil {
		t.Fatalf("parse 0x01 again: %v", err)
	}
	if !reflect.DeepEqual(first.Observations.Steps, second.Observations.Steps) || !reflect.DeepEqual(first.Observations.HeartRate, second.Observations.HeartRate) {
		t.Fatal("the same bytes and catalog produced different rows")
	}
}

func TestStepSeriesRejectsTruncatedFinalMinute(t *testing.T) {
	catalog := loadFixtureCatalog(t)
	window := loadFixtureWindow(t)
	raw := fixtureBytes(t, health.TypeActivity)[:16892]
	batch, err := ParseBlobs(catalog, map[string][]byte{health.TypeActivity: raw}, window)
	if err != nil {
		t.Fatalf("parse truncated 0x01: %v", err)
	}
	result := batch.Types[health.TypeActivity]
	if result.Status != StatusRejected || len(result.Warnings) != 1 ||
		result.Warnings[0].String() != "type_rejected key=0x01 reason=invalid_framing offset=16888" {
		t.Fatalf("result = %+v, want the type rejected at the truncated minute", result)
	}
	if len(batch.Observations.Steps) != 0 || len(batch.Observations.HeartRate) != 0 {
		t.Fatalf("rows = %d steps %d hr, want none from the complete prefix",
			len(batch.Observations.Steps), len(batch.Observations.HeartRate))
	}
}

func TestStepSeriesRejectsInteriorBoundary(t *testing.T) {
	catalog := Catalog{Chunked: []catalogEntry{{
		Code: health.TypeActivity,
		RoundSegments: []roundSegment{
			{ByteOffset: 0, RoundStart: "2026-06-21T11:16:00"},
			{ByteOffset: 633, RoundStart: "2026-06-21T12:35:00"},
		},
	}}}
	batch, err := ParseBlobs(catalog,
		map[string][]byte{health.TypeActivity: fixtureBytes(t, health.TypeActivity)}, loadFixtureWindow(t))
	if err != nil {
		t.Fatalf("parse blobs: %v, want the failure confined to the type", err)
	}
	result := batch.Types[health.TypeActivity]
	if result.Status != StatusRejected {
		t.Fatalf("status = %q, want rejected", result.Status)
	}
	if len(result.Warnings) != 1 || result.Warnings[0].Reason != ErrCodeInvalidFraming {
		t.Fatalf("warnings = %v, want invalid_framing", result.Warnings)
	}
}
