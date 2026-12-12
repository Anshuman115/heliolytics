package parse

import (
	"encoding/binary"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func spo2Window() Window {
	return Window{Now: time.Date(2026, 6, 22, 11, 0, 0, 0, time.UTC)}
}

func parseSpO2Fixture(t *testing.T, payload []byte, offsets []int) ([]health.SpO2Sample, TypeResult, error) {
	t.Helper()
	batch, err := ParseBlobs(segmentCatalog(health.TypeSpO2, offsets),
		map[string][]byte{health.TypeSpO2: payload}, spo2Window())
	if err != nil {
		return nil, TypeResult{}, err
	}
	return batch.Observations.SpO2, batch.Types[health.TypeSpO2], nil
}

func TestSpO2TwoRoundsUseCatalogOffsets(t *testing.T) {
	boundaries := loadSpo2Boundaries(t)
	payload := boundaries.file(t, "normal-two-rounds.bin")
	rows, result, err := parseSpO2Fixture(t, payload, boundaries.offsets(t, "normal-two-rounds.bin"))
	if err != nil {
		t.Fatalf("parse 0x25: %v", err)
	}
	if len(rows) != 2 || result.Rows != 2 || result.Dropped != 0 {
		t.Fatalf("rows=%v result=%+v, want two accepted rounds", rows, result)
	}
	wantTimes := []time.Time{
		time.Date(2026, 6, 22, 10, 0, 0, 0, time.UTC),
		time.Date(2026, 6, 22, 10, 1, 0, 0, time.UTC),
	}
	for i, want := range wantTimes {
		if !rows[i].At.Equal(want) || rows[i].Pct != 98 || rows[i].Source != health.TypeSpO2 {
			t.Errorf("row %d = %+v, want 98 percent at %s", i, rows[i], formatFixtureTime(want))
		}
	}
	if rows[0].Mode != "manual" || rows[1].Mode != "auto" {
		t.Errorf("modes = %q/%q, want manual/auto", rows[0].Mode, rows[1].Mode)
	}
}

func TestSpO2SleepTwoRoundsStayRawOnly(t *testing.T) {
	boundaries := loadSpo2Boundaries(t)
	payload := boundaries.file(t, "sleep-two-rounds.bin")
	batch, err := ParseBlobs(segmentCatalog(health.TypeSpO2Sleep, boundaries.offsets(t, "sleep-two-rounds.bin")),
		map[string][]byte{health.TypeSpO2Sleep: payload}, spo2Window())
	if err != nil {
		t.Fatalf("parse 0x26: %v", err)
	}
	result := batch.Types[health.TypeSpO2Sleep]
	if result.Status != StatusRawOnly || result.Rows != 0 || result.Dropped != 2 || result.ProcessedThrough != nil {
		t.Fatalf("result = %+v, want raw_only with two placeholders", result)
	}
	if len(result.Warnings) != 1 || result.Warnings[0].String() != "spo2_sleep_placeholder offset=1 count=2" {
		t.Fatalf("warnings = %v", result.Warnings)
	}
	if len(batch.Observations.SpO2) != 0 {
		t.Fatalf("0x26 produced %d measured rows", len(batch.Observations.SpO2))
	}
}

func TestSpO2WrongVersionStaysRawOnly(t *testing.T) {
	boundaries := loadSpo2Boundaries(t)
	rows, result, err := parseSpO2Fixture(t, boundaries.file(t, "wrong-version.bin"),
		boundaries.offsets(t, "wrong-version.bin"))
	if err != nil {
		t.Fatalf("parse 0x25: %v", err)
	}
	if len(rows) != 0 || result.Status != StatusRawOnly {
		t.Fatalf("rows=%d result=%+v, want an unsupported layout kept raw", len(rows), result)
	}
	if len(result.Warnings) != 1 || result.Warnings[0].Code != ErrCodeUnsupportedVersion {
		t.Fatalf("warnings = %v, want unsupported_version", result.Warnings)
	}
}

func TestSpO2TrailingFragmentRejectsTheType(t *testing.T) {
	boundaries := loadSpo2Boundaries(t)
	payload := boundaries.file(t, "normal-trailing-fragment.bin")
	rows, result, err := parseSpO2Fixture(t, payload, boundaries.offsets(t, "normal-trailing-fragment.bin"))
	if err != nil {
		t.Fatalf("parse 0x25: %v", err)
	}
	if len(rows) != 0 || result.Status != StatusRejected {
		t.Fatalf("rows=%d result=%+v, want no rows from the two complete rounds", len(rows), result)
	}
	if len(result.Warnings) != 1 || result.Warnings[0].String() != "type_rejected key=0x25 reason=invalid_framing offset=132" {
		t.Fatalf("warnings = %v", result.Warnings)
	}
}

func TestSpO2ValueAndModeBoundaries(t *testing.T) {
	boundaries := loadSpo2Boundaries(t)
	accepted := []struct {
		name string
		pct  int
		mode string
	}{
		{name: "manual-98", pct: 98, mode: "manual"},
		{name: "automatic-98", pct: 98, mode: "auto"},
		{name: "pct-70", pct: 70, mode: "manual"},
		{name: "pct-100", pct: 100, mode: "manual"},
	}
	for _, test := range accepted {
		t.Run(test.name, func(t *testing.T) {
			rows, result, err := parseSpO2Fixture(t, boundaries.hexCase(t, test.name), nil)
			if err != nil {
				t.Fatalf("parse case: %v", err)
			}
			if len(rows) != 1 || result.Dropped != 0 {
				t.Fatalf("rows=%v result=%+v, want one accepted sample", rows, result)
			}
			if rows[0].Pct != test.pct || rows[0].Mode != test.mode {
				t.Fatalf("row = %+v, want %d percent %s", rows[0], test.pct, test.mode)
			}
		})
	}
	for _, name := range []string{"pct-69", "pct-101", "pct-127-masked"} {
		t.Run(name, func(t *testing.T) {
			rows, result, err := parseSpO2Fixture(t, boundaries.hexCase(t, name), nil)
			if err != nil {
				t.Fatalf("parse case: %v", err)
			}
			if len(rows) != 1 || !rows[0].OutOfRange || result.Rows != 0 || result.Flagged != 1 ||
				result.Dropped != 0 || result.ProcessedThrough != nil {
				t.Fatalf("rows=%v result=%+v, want one flagged sample and no progress", rows, result)
			}
		})
	}
}

func TestSpO2RepeatedVersionBytesInsideTailAreNotFraming(t *testing.T) {
	boundaries := loadSpo2Boundaries(t)
	rows, result, err := parseSpO2Fixture(t, boundaries.hexCase(t, "repeated-02-tail"), nil)
	if err != nil {
		t.Fatalf("parse case: %v", err)
	}
	if len(rows) != 1 || rows[0].Pct != 98 || result.Status != statusAccepted {
		t.Fatalf("rows=%v result=%+v, want one 98 percent sample", rows, result)
	}
}

func TestSpO2RejectsHeaderlessAndIncompleteRounds(t *testing.T) {
	boundaries := loadSpo2Boundaries(t)
	tests := []struct {
		name   string
		status string
		want   string
	}{
		{name: "headerless-65", status: StatusRawOnly, want: "unsupported_version offset=0 count=0"},
		{name: "incomplete-first-record", status: StatusRejected,
			want: "type_rejected key=0x25 reason=invalid_framing offset=1"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			rows, result, err := parseSpO2Fixture(t, boundaries.hexCase(t, test.name), nil)
			if err != nil {
				t.Fatalf("parse case: %v", err)
			}
			if len(rows) != 0 || result.Status != test.status {
				t.Fatalf("rows=%d result=%+v, want status %s", len(rows), result, test.status)
			}
			if len(result.Warnings) != 1 || result.Warnings[0].String() != test.want {
				t.Fatalf("warnings = %v, want %s", result.Warnings, test.want)
			}
		})
	}
}

func TestSpO2TruncatedFinalRoundRejectsEarlierRecords(t *testing.T) {
	boundaries := loadSpo2Boundaries(t)
	payload := boundaries.hexCase(t, "truncated-final-round")
	rows, result, err := parseSpO2Fixture(t, payload, boundaries.offsets(t, "truncated-final-round"))
	if err != nil {
		t.Fatalf("parse case: %v", err)
	}
	if len(rows) != 0 || result.Status != StatusRejected {
		t.Fatalf("rows=%d result=%+v, want no rows from the complete first round", len(rows), result)
	}
	if len(result.Warnings) != 1 || result.Warnings[0].String() != "type_rejected key=0x25 reason=invalid_framing offset=67" {
		t.Fatalf("warnings = %v", result.Warnings)
	}
}

func TestSpO2SleepWrongVersionStaysRawOnly(t *testing.T) {
	boundaries := loadSpo2Boundaries(t)
	batch, err := ParseBlobs(Catalog{}, map[string][]byte{
		health.TypeSpO2Sleep: boundaries.hexCase(t, "sleep-wrong-version"),
	}, spo2Window())
	if err != nil {
		t.Fatalf("parse 0x26: %v", err)
	}
	result := batch.Types[health.TypeSpO2Sleep]
	if result.Status != StatusRawOnly {
		t.Fatalf("0x26 = %+v, want raw_only", result)
	}
	if len(result.Warnings) != 1 || result.Warnings[0].Code != ErrCodeUnsupportedVersion {
		t.Fatalf("warnings = %v, want unsupported_version", result.Warnings)
	}
}

func TestSpO2SleepNonPlaceholderStaysRaw(t *testing.T) {
	boundaries := loadSpo2Boundaries(t)
	batch, err := ParseBlobs(Catalog{}, map[string][]byte{
		health.TypeSpO2Sleep: boundaries.hexCase(t, "sleep-non-placeholder"),
	}, spo2Window())
	if err != nil {
		t.Fatalf("parse 0x26: %v", err)
	}
	result := batch.Types[health.TypeSpO2Sleep]
	if result.Rows != 0 || result.Dropped != 1 || result.Status != StatusRawOnly {
		t.Fatalf("result = %+v, want an unvalidated raw record", result)
	}
	if len(result.Warnings) != 1 || result.Warnings[0].String() != "spo2_sleep_unvalidated offset=1 count=1" {
		t.Fatalf("warnings = %v", result.Warnings)
	}
}

func TestSpO2RejectsSamplesBeyondTheNextRoundCursor(t *testing.T) {
	record := make([]byte, spo2Stride)
	binary.LittleEndian.PutUint32(record[0:], uint32(time.Date(2026, 6, 22, 10, 0, 0, 0, time.UTC).Unix()))
	record[4] = 0x62
	payload := append([]byte{headeredRoundVersion}, record...)
	payload = append(payload, headeredRoundVersion)
	payload = append(payload, record...)

	catalog := Catalog{Chunked: []catalogEntry{{
		Code: health.TypeSpO2,
		RoundSegments: []roundSegment{
			{ByteOffset: 0, RoundStart: "2026-06-22T15:00:00"},
			{ByteOffset: 66, RoundStart: "2026-06-22T14:00:00"},
		},
	}}}
	batch, err := ParseBlobs(catalog, map[string][]byte{health.TypeSpO2: payload}, spo2Window())
	if err != nil {
		t.Fatalf("parse 0x25: %v", err)
	}
	result := batch.Types[health.TypeSpO2]
	rows := batch.Observations.SpO2
	if len(rows) != 2 || rows[0].OutOfRange || !rows[1].OutOfRange || result.Rows != 1 || result.Flagged != 1 || result.Dropped != 0 {
		t.Fatalf("rows=%+v result=%+v, want the first round flagged by the cursor bound beside the eligible one at the same instant", rows, result)
	}
}

func TestSpO2SleepRealFixtureIsRawOnly(t *testing.T) {
	batch, err := ParseBlobs(Catalog{}, map[string][]byte{
		health.TypeSpO2Sleep: fixtureBytes(t, health.TypeSpO2Sleep),
	}, loadFixtureWindow(t))
	if err != nil {
		t.Fatalf("parse 0x26: %v", err)
	}
	result := batch.Types[health.TypeSpO2Sleep]
	if result.Rows != 0 || result.Dropped != 13 || result.ProcessedThrough != nil {
		t.Fatalf("result = %+v, want 13 raw placeholders", result)
	}
	if len(result.Warnings) != 1 || result.Warnings[0].String() != "spo2_sleep_placeholder offset=1 count=13" {
		t.Fatalf("warnings = %v", result.Warnings)
	}
}
