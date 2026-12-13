package parse

import (
	"encoding/binary"
	"testing"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func temperatureRecord(hundredths int16) []byte {
	record := make([]byte, temperatureStride)
	record[0], record[1] = 0xFF, 0x7F
	binary.LittleEndian.PutUint16(record[2:], uint16(hundredths))
	record[4], record[5], record[6], record[7] = 0x5A, 0x5A, 0x5A, 0x5A
	return record
}

func TestTemperatureRealFixtureKeepsHundredths(t *testing.T) {
	rows, result, err := parseTemperature(fixtureBytes(t, health.TypeTemperature),
		loadFixtureCatalog(t), loadFixtureWindow(t))
	if err != nil {
		t.Fatalf("parse 0x2E: %v", err)
	}
	if len(rows) != 2120 || result.Rows != 2120 || result.Dropped != 0 {
		t.Fatalf("rows=%d result=%+v, want 2120 raw samples", len(rows), result)
	}
	if rows[0].CentiC != 3212 {
		t.Fatalf("first temperature = %d hundredths, want 3212", rows[0].CentiC)
	}
	minimum, maximum := rows[0].CentiC, rows[0].CentiC
	for _, row := range rows {
		minimum = min(minimum, row.CentiC)
		maximum = max(maximum, row.CentiC)
	}
	if minimum != 2868 || maximum != 3500 {
		t.Fatalf("temperature range = %d..%d, want 2868..3500", minimum, maximum)
	}
}

func TestTemperatureSentinelsAndDomain(t *testing.T) {
	accepted := []int16{3212, 0, 5000}
	dropped := []int16{-1, 0x7FFF, 5001, -100}
	var raw []byte
	for _, value := range accepted {
		raw = append(raw, temperatureRecord(value)...)
	}
	for _, value := range dropped {
		raw = append(raw, temperatureRecord(value)...)
	}
	catalog := Catalog{Chunked: []catalogEntry{{
		Code: health.TypeTemperature, RoundStart: "2026-07-25T23:59:00",
	}}}
	batch, err := ParseBlobs(catalog, map[string][]byte{health.TypeTemperature: raw}, catalogWindow())
	if err != nil {
		t.Fatalf("parse 0x2E: %v", err)
	}
	rows := batch.Observations.Temperature
	if len(rows) != len(accepted)+len(dropped) {
		t.Fatalf("rows = %d, want every sample retained", len(rows))
	}
	for i, want := range append(append([]int16{}, accepted...), dropped...) {
		if rows[i].CentiC != int(want) || rows[i].OutOfRange != (i >= len(accepted)) {
			t.Errorf("row %d = %+v, want %d hundredths flagged %v", i, rows[i], want, i >= len(accepted))
		}
	}
	result := batch.Types[health.TypeTemperature]
	if result.Rows != len(accepted) || result.Flagged != len(dropped) || result.Dropped != 0 {
		t.Errorf("result = %+v, want %d eligible, %d flagged, none dropped", result, len(accepted), len(dropped))
	}
}
