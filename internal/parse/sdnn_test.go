package parse

import (
	"encoding/binary"
	"fmt"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func sdnnRecord(ts int64, tz byte, centi uint32) []byte {
	raw := make([]byte, 9)
	binary.LittleEndian.PutUint32(raw[0:], uint32(ts))
	raw[4] = tz
	binary.LittleEndian.PutUint32(raw[5:], centi)
	return raw
}

func TestSDNNRecordValues(t *testing.T) {
	now := time.Date(2026, 7, 26, 12, 0, 0, 0, time.UTC)
	base := int64(1782020813)
	cases := []struct {
		name    string
		ts      int64
		tz      byte
		centi   uint32
		wantTZ  int8
		flagged bool
	}{
		{"capture 39.73 ms", base, 22, 3973, 22, false},
		{"negative timezone", base, 0xec, 3973, -20, false},
		{"low boundary", base, 22, 100, 22, false},
		{"below range", base, 22, 99, 22, true},
		{"high boundary", base, 22, 40000, 22, false},
		{"above range", base, 22, 40001, 22, true},
		{"raw zero", base, 22, 0, 22, true},
		{"raw u32 max", base, 22, 4294967295, 22, true},
		{"before floor", 1704067199, 22, 3973, 22, true},
		{"at floor", 1704067200, 22, 3973, 22, false},
		{"future boundary", now.Unix() + 120, 22, 3973, 22, false},
		{"beyond future grace", now.Unix() + 121, 22, 3973, 22, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rows, result, err := parseSDNN(sdnnRecord(tc.ts, tc.tz, tc.centi), Catalog{}, Window{Now: now})
			if err != nil || len(rows) != 1 {
				t.Fatalf("parse = %+v, %v; want one row", rows, err)
			}
			r := rows[0]
			if r.At.Unix() != tc.ts || r.TZQuarterHours != tc.wantTZ ||
				r.SDNNCentiMS != int64(tc.centi) || r.OutOfRange != tc.flagged {
				t.Fatalf("row = %+v; want epoch %d, tz %d, centi %d, flagged %v",
					r, tc.ts, tc.wantTZ, tc.centi, tc.flagged)
			}
			wantRows, wantFlagged := 1, 0
			if tc.flagged {
				wantRows, wantFlagged = 0, 1
			}
			if result.Status != statusAccepted || result.Rows != wantRows || result.Flagged != wantFlagged {
				t.Fatalf("result = %+v, want rows %d flagged %d", result, wantRows, wantFlagged)
			}
		})
	}
}

func TestSDNNPageFragmentRejectsOnlySDNN(t *testing.T) {
	at := time.Date(2026, 7, 26, 6, 0, 0, 0, time.UTC)
	raw := append(sdnnRecord(at.Unix(), 22, 3973), 0x01, 0x02, 0x03, 0x04, 0x05)
	catalog := Catalog{Chunked: []catalogEntry{{
		Code: health.TypeSDNN, RoundSegments: []roundSegment{{ByteOffset: 0}, {ByteOffset: 9}},
	}}}
	respiration := scalarRecord(at.Unix(), 22, 15, 8)
	batch, err := ParseBlobs(catalog, map[string][]byte{
		health.TypeSDNN:        raw,
		health.TypeRespiration: respiration,
	}, Window{Now: at.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	result := batch.Types[health.TypeSDNN]
	want := fmt.Sprintf("type_rejected key=%s reason=invalid_framing offset=9", health.TypeSDNN)
	if result.Status != StatusRejected || result.Rows != 0 || len(result.Warnings) != 1 ||
		result.Warnings[0].String() != want || len(batch.Observations.SDNN) != 0 {
		t.Fatalf("fragment = %+v want %q with no rows", result, want)
	}
	sibling := batch.Types[health.TypeRespiration]
	if sibling.Status != statusAccepted || sibling.Rows != 1 || len(batch.Observations.Resp) != 1 {
		t.Fatalf("sibling = %+v rows=%d", sibling, len(batch.Observations.Resp))
	}
}
