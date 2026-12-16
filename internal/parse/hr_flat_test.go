package parse

import (
	"encoding/binary"
	"slices"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func flatRecord(at time.Time, fields ...byte) []byte {
	return append(binary.LittleEndian.AppendUint32(nil, uint32(at.Unix())), fields...)
}

func TestHRFlatEligibilityAndPrecedence(t *testing.T) {
	at := time.Unix(1782020813, 0).UTC()
	for _, tc := range []struct {
		source   string
		min, max byte
	}{
		{health.TypeHRManual, 25, 250},
		{health.TypeHRFlatOlder, 30, 220},
		{health.TypeHRFlat, 30, 220},
	} {
		t.Run(tc.source, func(t *testing.T) {
			record := func(at time.Time, bpm byte) []byte {
				if tc.source == health.TypeHRManual {
					return flatRecord(at, 0xEC, bpm)
				}
				return flatRecord(at, bpm)
			}
			before := time.Date(2023, 12, 31, 23, 59, 59, 0, time.UTC)
			tooLate := at.Add(121 * time.Second)
			lastAllowed := at.Add(120 * time.Second)
			raw := slices.Concat(record(at, tc.max), record(at, tc.min), record(at, tc.min-1),
				record(at, tc.max+1), record(before, 70), record(lastAllowed, tc.max), record(tooLate, 70))
			rows, result, err := parseHRFlat(tc.source, raw, Catalog{}, Window{Now: at})
			if err != nil || result.Rows != 2 || result.Flagged != 3 || len(rows) != 5 {
				t.Fatalf("rows %+v, result %+v, err %v", rows, result, err)
			}
			if !rows[0].At.Equal(before) || !rows[0].OutOfRange || !rows[1].At.Equal(at) || rows[1].OutOfRange || rows[1].BPM != int(tc.min) ||
				!rows[2].At.Equal(at) || !rows[2].OutOfRange || rows[2].BPM != int(tc.max)+1 ||
				!rows[3].At.Equal(lastAllowed) || rows[3].OutOfRange || !rows[4].At.Equal(tooLate) || !rows[4].OutOfRange {
				t.Fatalf("unexpected observations %+v", rows)
			}
		})
	}
}

func TestHRFlatRejectsRecordSplitAcrossPages(t *testing.T) {
	at := time.Unix(1782020813, 0).UTC()
	catalog, err := ParseCatalog([]byte(`{"chunked":[{"code":"0x55","roundSegments":[{"byteOffset":0},{"byteOffset":7}]}]}`), "")
	if err != nil {
		t.Fatal(err)
	}
	result, err := ParseBlobs(catalog, map[string][]byte{"0x55": slices.Concat(flatRecord(at, 76), flatRecord(at.Add(time.Second), 76))}, Window{Now: at})
	if err != nil {
		t.Fatal(err)
	}
	bad := result.Types["0x55"]
	if len(result.Observations.HeartRate) != 0 || bad.Status != StatusRejected || len(bad.Warnings) != 1 || bad.Warnings[0].ByteOffset != 5 {
		t.Fatalf("cross-page record leaked: %+v", result)
	}
}

func TestHRFlatDocumentedVectors(t *testing.T) {
	at := time.Unix(1782020813, 0).UTC()
	manual, result, err := parseHRFlat(health.TypeHRManual, slices.Concat(flatRecord(at, 0x16, 72), flatRecord(at.Add(time.Second), 0xEC, 70), flatRecord(at.Add(2*time.Second), 0, 29)), Catalog{}, Window{Now: at})
	if err != nil || result.Rows != 3 || len(manual) != 3 {
		t.Fatalf("manual rows %+v, result %+v, err %v", manual, result, err)
	}
	want := []health.HeartRateSample{
		{At: at, Source: health.TypeHRManual, BPM: 72, TZQuarterHours: 22},
		{At: at.Add(time.Second), Source: health.TypeHRManual, BPM: 70, TZQuarterHours: -20},
		{At: at.Add(2 * time.Second), Source: health.TypeHRManual, BPM: 29},
	}
	if !slices.Equal(manual, want) {
		t.Fatalf("manual observations %+v, want %+v", manual, want)
	}

	flat, result, err := parseHRFlat(health.TypeHRFlat, slices.Concat(flatRecord(at, 76), flatRecord(at.Add(time.Second), 76)), Catalog{}, Window{Now: at})
	if err != nil || result.Rows != 2 || !slices.Equal(flat, []health.HeartRateSample{
		{At: at, Source: health.TypeHRFlat, BPM: 76},
		{At: at.Add(time.Second), Source: health.TypeHRFlat, BPM: 76},
	}) {
		t.Fatalf("0x55 June records %+v, result %+v, err %v", flat, result, err)
	}
}
