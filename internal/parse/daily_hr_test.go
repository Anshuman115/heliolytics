package parse

import (
	"encoding/binary"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func dailyHRRecord(ts int64, tz, bpm byte) []byte {
	var raw [6]byte
	binary.LittleEndian.PutUint32(raw[:], uint32(ts))
	raw[4], raw[5] = tz, bpm
	return raw[:]
}

func TestDailyHRRecordValues(t *testing.T) {
	const ts = 1782020813
	now := time.Unix(ts, 0)
	for _, tc := range []struct {
		name    string
		code    string
		max     int16
		ts      int64
		tz, bpm byte
		wantTZ  int16
		flagged bool
	}{
		{"resting capture", health.TypeDailyRestingHR, 120, ts, 22, 48, 22, false},
		{"maximum capture", health.TypeDailyMaxHR, 220, ts, 0xc8, 172, -56, false},
		{"resting below range", health.TypeDailyRestingHR, 120, ts, 22, 29, 22, true},
		{"resting low boundary", health.TypeDailyRestingHR, 120, ts, 22, 30, 22, false},
		{"resting high boundary", health.TypeDailyRestingHR, 120, ts, 22, 120, 22, false},
		{"resting above range", health.TypeDailyRestingHR, 120, ts, 22, 121, 22, true},
		{"maximum below range", health.TypeDailyMaxHR, 220, ts, 22, 29, 22, true},
		{"maximum low boundary", health.TypeDailyMaxHR, 220, ts, 22, 30, 22, false},
		{"future boundary", health.TypeDailyMaxHR, 220, ts + 120, 22, 220, 22, false},
		{"maximum above range", health.TypeDailyMaxHR, 220, ts, 22, 221, 22, true},
		{"beyond future grace", health.TypeDailyMaxHR, 220, ts + 121, 22, 220, 22, true},
		{"before floor", health.TypeDailyRestingHR, 120, 1704067199, 22, 48, 22, true},
		{"at floor", health.TypeDailyRestingHR, 120, 1704067200, 22, 48, 22, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows, _, err := parseDailyHR(tc.code, dailyHRRecord(tc.ts, tc.tz, tc.bpm), Catalog{}, Window{Now: now}, tc.max)
			if err != nil || len(rows) != 1 {
				t.Fatalf("parse = %+v, %v; want one row", rows, err)
			}
			r := rows[0]
			if r.At.Unix() != tc.ts || r.TZQuarterHours != tc.wantTZ || r.BPM != int16(tc.bpm) || r.OutOfRange != tc.flagged {
				t.Fatalf("row = %+v; want epoch %d, tz %d, bpm %d, flagged %v", r, tc.ts, tc.wantTZ, tc.bpm, tc.flagged)
			}
		})
	}
}

func TestDailyHRRecordCannotCrossPage(t *testing.T) {
	raw := dailyHRRecord(1782020813, 22, 48)
	cat := Catalog{Chunked: []catalogEntry{{Code: health.TypeDailyRestingHR, RoundSegments: []roundSegment{{ByteOffset: 0}, {ByteOffset: 5}}}}}
	batch, err := ParseBlobs(cat, map[string][]byte{health.TypeDailyRestingHR: raw, health.TypeDailyMaxHR: raw}, Window{Now: time.Unix(1782020813, 0)})
	if err != nil {
		t.Fatal(err)
	}
	result := batch.Types[health.TypeDailyRestingHR]
	if result.Status != StatusRejected || len(result.Warnings) != 1 || result.Warnings[0].Reason != ErrCodeInvalidFraming || len(batch.Observations.DailyRestingHR) != 0 || len(batch.Observations.DailyMaxHR) != 1 {
		t.Fatalf("page fragment did not reject only the resting HR part: %+v", batch)
	}
}
