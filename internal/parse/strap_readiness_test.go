package parse

import (
	"encoding/binary"
	"slices"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func strapRecord(day time.Time, updatedAt uint32, score byte) []byte {
	record := make([]byte, strapReadinessStride)
	binary.LittleEndian.PutUint32(record, uint32(day.Unix()))
	binary.LittleEndian.PutUint32(record[4:], updatedAt)
	copy(record[8:], []byte{16, 4, 62, 66, 1, 4, 3, score, 0xFF, 0xFF, 89, 100, 86, 100})
	return record
}

func strapReply(status, count byte, records ...[]byte) []byte {
	return append([]byte{strapReadinessReply, status, count}, slices.Concat(records...)...)
}

func TestParseStrapReadiness(t *testing.T) {
	day := time.Unix(1_792_094_400, 0).UTC()
	window := Window{Now: day.Add(48 * time.Hour)}
	edited := func(offset int, value byte) []byte {
		record := strapRecord(day, 1, 91)
		record[offset] = value
		return record
	}
	tests := []struct {
		name     string
		raw      []byte
		scores   []uint8
		flagged  int
		warnings int
		invalid  bool
	}{
		{name: "record", raw: strapReply(0, 1, strapRecord(day, 1, 91)), scores: []uint8{91}},
		{name: "no data", raw: strapReply(2, 0)},
		{name: "other status ignores body", raw: strapReply(1, 1, []byte{1, 2})},
		{name: "count mismatch", raw: strapReply(0, 2, strapRecord(day, 1, 91)), scores: []uint8{91}, warnings: 1},
		{name: "later update wins", raw: strapReply(0, 2, strapRecord(day, 2, 80), strapRecord(day, 1, 70)), scores: []uint8{80}},
		{name: "equal update takes later record", raw: strapReply(0, 2, strapRecord(day, 1, 80), strapRecord(day, 1, 70)), scores: []uint8{70}},
		{name: "score over 100", raw: strapReply(0, 1, strapRecord(day, 1, 101)), scores: []uint8{101}, flagged: 1},
		{name: "hrv unset", raw: strapReply(0, 1, edited(10, 255)), scores: []uint8{91}},
		{name: "hrv zero", raw: strapReply(0, 1, edited(10, 0)), scores: []uint8{91}, flagged: 1},
		{name: "resting hr unset", raw: strapReply(0, 1, edited(11, 255)), scores: []uint8{91}, flagged: 1},
		{name: "resting hr zero", raw: strapReply(0, 1, edited(11, 0)), scores: []uint8{91}, flagged: 1},
		{name: "resting hr low", raw: strapReply(0, 1, edited(11, 24)), scores: []uint8{91}, flagged: 1},
		{name: "day outside window", raw: strapReply(0, 1, strapRecord(day.AddDate(1, 0, 0), 1, 91)), scores: []uint8{91}, flagged: 1},
		{name: "short header", raw: []byte{9, 0}, invalid: true},
		{name: "wrong reply byte", raw: []byte{8, 0, 0}, invalid: true},
		{name: "trailing fragment", raw: strapReply(0, 1, strapRecord(day, 1, 91)[:43]), invalid: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rows, result, err := parseStrapReadiness(tc.raw, Catalog{}, window)
			if (err != nil) != tc.invalid {
				t.Fatalf("err = %v", err)
			}
			var scores []uint8
			for _, row := range rows {
				scores = append(scores, row.Score)
			}
			if !slices.Equal(scores, tc.scores) || result.Flagged != tc.flagged || len(result.Warnings) != tc.warnings {
				t.Fatalf("scores = %v result = %+v", scores, result)
			}
		})
	}
}

func TestParseStrapReadinessUnsetHRVIsNil(t *testing.T) {
	day := time.Unix(1_792_094_400, 0).UTC()
	record := strapRecord(day, 1, 91)
	record[10] = 0xFF
	rows, _, err := parseStrapReadiness(strapReply(0, 1, record), Catalog{}, Window{Now: day.Add(time.Hour)})
	if err != nil || len(rows) != 1 || rows[0].SleepHRVMs != nil || rows[0].OutOfRange {
		t.Fatalf("rows = %+v err = %v", rows, err)
	}
}

func TestParseStrapReadinessFields(t *testing.T) {
	day := time.Unix(1_792_094_400, 0).UTC()
	rows, _, err := parseStrapReadiness(strapReply(0, 1, strapRecord(day, 7, 91)), Catalog{},
		Window{Now: day.Add(time.Hour)})
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows = %v err = %v", rows, err)
	}
	row := rows[0]
	if !row.ScoredAt.Equal(day) || health.DayOf(row.ScoredAt).Format(health.DateLayout) != "2026-10-16" ||
		row.StrapUpdatedAt != 7 || row.SleepHRVMs == nil || *row.SleepHRVMs != 62 || row.SleepRHRBpm != 66 ||
		row.Score != 91 || *row.HRVScore != 89 || *row.SkinTempScore != 100 ||
		*row.RestingHRScore != 86 || *row.BreathingScore != 100 || row.OutOfRange {
		t.Fatalf("row = %+v", row)
	}
}
