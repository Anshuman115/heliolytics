package parse

import (
	"encoding/binary"
	"fmt"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func scalarRecord(epoch int64, timezone, value byte, stride int) []byte {
	record := make([]byte, stride)
	binary.LittleEndian.PutUint32(record[0:], uint32(epoch))
	record[4] = timezone
	record[5] = value
	return record
}

func TestHRVAndRespirationMatchRealFixtures(t *testing.T) {
	window := loadFixtureWindow(t)
	hrv, hrvResult, err := parseScalarRecords(hrvSpec, fixtureBytes(t, health.TypeHRV), window)
	if err != nil {
		t.Fatalf("parse 0x49: %v", err)
	}
	if len(hrv) != 306 || hrvResult.Rows != 306 || hrvResult.Dropped != 0 {
		t.Fatalf("HRV rows=%d result=%+v, want 306 accepted", len(hrv), hrvResult)
	}
	checkScalarRange(t, "hrv", hrvValues(hrv), 306, 39, 131)

	respiration, respirationResult, err := parseScalarRecords(respirationSpec, fixtureBytes(t, health.TypeRespiration), window)
	if err != nil {
		t.Fatalf("parse 0x38: %v", err)
	}
	if len(respiration) != 413 || respirationResult.Rows != 413 || respirationResult.Dropped != 0 {
		t.Fatalf("respiration rows=%d result=%+v, want 413 accepted", len(respiration), respirationResult)
	}
	checkScalarRange(t, "respiration", respValues(respiration), 413, 14, 19)
}

func TestScalarSeriesReadsTimezoneWithoutApplyingIt(t *testing.T) {
	at := time.Date(2026, 7, 26, 0, 0, 0, 0, time.UTC)
	for _, timezone := range []byte{0, 22, 0xEC, 100} {
		hrv, hrvResult, err := parseScalarRecords(hrvSpec, scalarRecord(at.Unix(), timezone, 50, 6), catalogWindow())
		if err != nil {
			t.Fatalf("0x49 timezone %d: %v", timezone, err)
		}
		if len(hrv) != 1 || hrvResult.Rows != 1 || !hrv[0].At.Equal(at) {
			t.Fatalf("0x49 timezone %d rows=%v result=%+v, want one row at %s", timezone, hrv, hrvResult, at)
		}

		respiration, respirationResult, err := parseScalarRecords(respirationSpec,
			scalarRecord(at.Unix(), timezone, 15, 8), catalogWindow())
		if err != nil {
			t.Fatalf("0x38 timezone %d: %v", timezone, err)
		}
		if len(respiration) != 1 || respirationResult.Rows != 1 || !respiration[0].At.Equal(at) {
			t.Fatalf("0x38 timezone %d rows=%v result=%+v, want one row at %s",
				timezone, respiration, respirationResult, at)
		}
	}
}

func TestScalarSeriesRejectsTruncatedRecordAfterCompletePrefix(t *testing.T) {
	base := time.Date(2026, 7, 25, 23, 0, 0, 0, time.UTC)
	hrvRaw := append(scalarRecord(base.Unix(), 22, 50, 6),
		scalarRecord(base.Add(time.Minute).Unix(), 22, 51, 6)...)
	hrvRaw = append(hrvRaw, 0x01, 0x02, 0x03)
	respirationRaw := append(scalarRecord(base.Unix(), 22, 15, 8),
		scalarRecord(base.Add(time.Minute).Unix(), 22, 16, 8)...)
	respirationRaw = append(respirationRaw, 0x01, 0x02, 0x03, 0x04, 0x05)

	for _, test := range []struct {
		code   string
		raw    []byte
		offset int
	}{
		{health.TypeHRV, hrvRaw, 12},
		{health.TypeRespiration, respirationRaw, 16},
	} {
		batch, err := ParseBlobs(Catalog{}, map[string][]byte{test.code: test.raw}, catalogWindow())
		if err != nil {
			t.Fatalf("%s: %v, want the failure confined to the type", test.code, err)
		}
		result := batch.Types[test.code]
		if result.Status != StatusRejected || result.Rows != 0 || len(batch.Observations.HRV) != 0 || len(batch.Observations.Resp) != 0 {
			t.Fatalf("%s result=%+v, want no rows from the complete prefix", test.code, result)
		}
		want := fmt.Sprintf("type_rejected key=%s reason=invalid_framing offset=%d", test.code, test.offset)
		if len(result.Warnings) != 1 || result.Warnings[0].String() != want {
			t.Fatalf("%s warnings = %v, want %q", test.code, result.Warnings, want)
		}
	}
}

func TestScalarSeriesFlagsValuesOutsideTheirDomain(t *testing.T) {
	base := time.Date(2026, 7, 25, 23, 0, 0, 0, time.UTC)
	hrvRaw := append(scalarRecord(base.Unix(), 22, 0, 6),
		scalarRecord(base.Add(time.Minute).Unix(), 22, 255, 6)...)
	hrv, hrvResult, err := parseScalarRecords(hrvSpec, hrvRaw, catalogWindow())
	if err != nil {
		t.Fatalf("parse HRV: %v", err)
	}
	if len(hrv) != 2 || hrvResult.Rows != 1 || hrvResult.Flagged != 1 || hrvResult.Dropped != 0 ||
		!hrv[0].OutOfRange || hrv[0].RMSSDMS != 0 || hrv[1].OutOfRange || hrv[1].RMSSDMS != 255 {
		t.Fatalf("HRV rows=%v result=%+v, want 0 flagged and 255 eligible", hrv, hrvResult)
	}
	if want := base.Add(time.Minute); hrvResult.ProcessedThrough == nil || !hrvResult.ProcessedThrough.Equal(want) {
		t.Fatalf("HRV through = %v, want %s", hrvResult.ProcessedThrough, want)
	}

	respirationRaw := append(scalarRecord(base.Unix(), 22, 3, 8),
		scalarRecord(base.Add(time.Minute).Unix(), 22, 41, 8)...)
	respirationRaw = append(respirationRaw, scalarRecord(base.Add(2*time.Minute).Unix(), 22, 4, 8)...)
	respirationRaw = append(respirationRaw, scalarRecord(base.Add(3*time.Minute).Unix(), 22, 40, 8)...)
	respiration, respirationResult, err := parseScalarRecords(respirationSpec, respirationRaw, catalogWindow())
	if err != nil {
		t.Fatalf("parse respiration: %v", err)
	}
	if len(respiration) != 4 || respirationResult.Rows != 2 || respirationResult.Flagged != 2 || respirationResult.Dropped != 0 {
		t.Fatalf("respiration rows=%v result=%+v, want 4 and 40 eligible, 3 and 41 flagged", respiration, respirationResult)
	}
	for i, flagged := range []bool{true, true, false, false} {
		if respiration[i].OutOfRange != flagged {
			t.Fatalf("respiration row %d = %+v, want flagged %v", i, respiration[i], flagged)
		}
	}
}
