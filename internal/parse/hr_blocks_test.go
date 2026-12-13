package parse

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func hrBlockFrame(start int64, count uint16, samples ...byte) []byte {
	frame := make([]byte, hrBlockHeaderSize+len(samples))
	binary.LittleEndian.PutUint32(frame[0:], uint32(start))
	binary.LittleEndian.PutUint16(frame[4:], count)
	copy(frame[hrBlockHeaderSize:], samples)
	return frame
}

func TestParseHRBlocksJuneHeader300Samples(t *testing.T) {
	header, err := hex.DecodeString("cd7a376a2c01")
	if err != nil {
		t.Fatal(err)
	}
	payload := make([]byte, 0, len(header)+300)
	payload = append(payload, header...)
	for i := range 300 {
		payload = append(payload, byte(60+(i%40)))
	}

	window := Window{Now: time.Unix(1782021200, 0).UTC()}
	batch, err := ParseBlobs(Catalog{}, map[string][]byte{health.TypeHRBlocks: payload}, window)
	if err != nil {
		t.Fatalf("parse 0x57: %v", err)
	}
	rows := batch.Observations.HeartRate
	if len(rows) != 300 {
		t.Fatalf("rows = %d, want 300", len(rows))
	}
	result := batch.Types[health.TypeHRBlocks]
	if result.Status != statusAccepted || result.Rows != 300 || result.Dropped != 0 || result.Flagged != 0 {
		t.Fatalf("result = %+v, want 300 eligible", result)
	}
	for i, row := range rows {
		wantAt := time.Unix(1782020813+int64(i), 0).UTC()
		if !row.At.Equal(wantAt) || row.Source != health.TypeHRBlocks || row.BPM != 60+(i%40) || row.OutOfRange {
			t.Fatalf("row[%d] = %+v, want at=%s bpm=%d eligible 0x57", i, row, wantAt, 60+(i%40))
		}
	}
	if wantThrough := time.Unix(1782021112, 0).UTC(); result.ProcessedThrough == nil || !result.ProcessedThrough.Equal(wantThrough) {
		t.Fatalf("processedThrough = %v, want %s", result.ProcessedThrough, wantThrough)
	}
}

func TestParseHRBlocksTrimsTrailingFFOnly(t *testing.T) {
	start := time.Date(2026, 7, 26, 1, 0, 0, 0, time.UTC)
	t.Run("count 10 with 3 trailing 0xFF gives 7 samples", func(t *testing.T) {
		raw := hrBlockFrame(start.Unix(), 10, 70, 71, 72, 73, 74, 75, 76, 0xFF, 0xFF, 0xFF)
		rows, result, err := parseHRBlocks(raw, Catalog{}, hrWindow(start))
		if err != nil {
			t.Fatalf("parse 0x57: %v", err)
		}
		if len(rows) != 7 || result.Rows != 7 || result.Dropped != 3 || result.Flagged != 0 {
			t.Fatalf("rows=%d result=%+v, want 7 rows and 3 dropped", len(rows), result)
		}
		for i, row := range rows {
			if row.BPM != 70+i || !row.At.Equal(start.Add(time.Duration(i)*time.Second)) {
				t.Fatalf("row[%d] = %+v", i, row)
			}
		}
	})

	t.Run("interior 0xFF stays flagged while trailing 0xFF is trimmed", func(t *testing.T) {
		raw := hrBlockFrame(start.Unix(), 6, 70, 0xFF, 72, 73, 0xFF, 0xFF)
		rows, result, err := parseHRBlocks(raw, Catalog{}, hrWindow(start))
		if err != nil {
			t.Fatalf("parse 0x57: %v", err)
		}
		if len(rows) != 4 || result.Rows != 3 || result.Flagged != 1 || result.Dropped != 2 {
			t.Fatalf("rows=%d result=%+v, want 3 eligible, 1 flagged, 2 dropped", len(rows), result)
		}
		if rows[1].BPM != 0xFF || !rows[1].OutOfRange || !rows[1].At.Equal(start.Add(time.Second)) {
			t.Fatalf("interior 0xFF row = %+v, want flagged 255 at +1s", rows[1])
		}
	})

	t.Run("zero-count block followed by normal block", func(t *testing.T) {
		secondStart := start.Add(5 * time.Minute)
		raw := append(hrBlockFrame(start.Unix(), 0), hrBlockFrame(secondStart.Unix(), 2, 82, 84)...)
		rows, result, err := parseHRBlocks(raw, Catalog{}, hrWindow(secondStart))
		if err != nil {
			t.Fatalf("parse 0x57: %v", err)
		}
		if len(rows) != 2 || result.Rows != 2 || result.Dropped != 0 || result.Flagged != 0 {
			t.Fatalf("rows=%d result=%+v, want 2 rows from second block", len(rows), result)
		}
		if !rows[0].At.Equal(secondStart) || rows[0].BPM != 82 ||
			!rows[1].At.Equal(secondStart.Add(time.Second)) || rows[1].BPM != 84 {
			t.Fatalf("rows = %+v", rows)
		}
	})
}

func TestParseHRBlocksOverlapAndBoundaries(t *testing.T) {
	start := time.Date(2026, 7, 26, 2, 0, 0, 0, time.UTC)

	t.Run("overlapping seconds keep later eligible and never displace eligible with flagged", func(t *testing.T) {
		raw := append(
			hrBlockFrame(start.Unix(), 3, 70, 75, 80),
			hrBlockFrame(start.Unix(), 3, 95, 29, 221)...,
		)
		rows, result, err := parseHRBlocks(raw, Catalog{}, hrWindow(start))
		if err != nil {
			t.Fatalf("parse 0x57: %v", err)
		}
		// Second 0: 95 displaced 70 (1 eligible).
		// Second 1: eligible 75 stayed + flagged 29 kept.
		// Second 2: eligible 80 stayed + flagged 221 kept.
		if result.Rows != 3 || result.Flagged != 2 || len(rows) != 5 {
			t.Fatalf("rows=%+v result=%+v, want 3 eligible + 2 flagged", rows, result)
		}
		if rows[0].At != start || rows[0].BPM != 95 || rows[0].OutOfRange {
			t.Fatalf("second 0 = %+v, want eligible 95", rows[0])
		}
		if rows[1].BPM != 75 || rows[1].OutOfRange || rows[2].BPM != 29 || !rows[2].OutOfRange {
			t.Fatalf("second 1 = %+v / %+v", rows[1], rows[2])
		}
		if rows[3].BPM != 80 || rows[3].OutOfRange || rows[4].BPM != 221 || !rows[4].OutOfRange {
			t.Fatalf("second 2 = %+v / %+v", rows[3], rows[4])
		}
	})

	t.Run("bpm 29/30/220/221 boundaries and S1 window", func(t *testing.T) {
		raw := hrBlockFrame(start.Unix(), 4, 29, 30, 220, 221)
		// Add one before floor (2023-12-31T23:59:59Z) and one beyond Now+120s.
		beforeFloor := time.Date(2023, 12, 31, 23, 59, 59, 0, time.UTC)
		future := start.Add(time.Hour + 121*time.Second)
		raw = append(raw, hrBlockFrame(beforeFloor.Unix(), 1, 70)...)
		raw = append(raw, hrBlockFrame(future.Unix(), 1, 70)...)

		rows, result, err := parseHRBlocks(raw, Catalog{}, hrWindow(start))
		if err != nil {
			t.Fatalf("parse 0x57: %v", err)
		}
		if result.Rows != 2 || result.Flagged != 4 || len(rows) != 6 {
			t.Fatalf("rows=%+v result=%+v, want 2 eligible + 4 flagged", rows, result)
		}
		// Order is sorted by timestamp: beforeFloor (flagged), start..start+3 (29 flagged, 30 ok, 220 ok, 221 flagged), future (flagged).
		want := []struct {
			bpm     int
			flagged bool
		}{
			{70, true},
			{29, true},
			{30, false},
			{220, false},
			{221, true},
			{70, true},
		}
		for i, w := range want {
			if rows[i].BPM != w.bpm || rows[i].OutOfRange != w.flagged {
				t.Fatalf("row[%d] = %+v, want bpm=%d flagged=%v", i, rows[i], w.bpm, w.flagged)
			}
		}
	})
}

func TestParseHRBlocksFramingErrorsRejectOnly0x57(t *testing.T) {
	start := time.Date(2026, 7, 26, 4, 0, 0, 0, time.UTC)
	overflow := hrBlockFrame(start.Unix(), 10, 80, 81)
	trailingHeader := append(hrBlockFrame(start.Unix(), 1, 80), 0x01, 0x02, 0x03)
	// First page says count=5 in a 7-byte page (only 1 sample byte before second page starts at offset 7).
	crossPageRaw := append(hrBlockFrame(start.Unix(), 5, 80), hrBlockFrame(start.Add(10*time.Second).Unix(), 1, 81)...)
	crossPageCatalog := Catalog{Chunked: []catalogEntry{
		{Code: health.TypeActivity, RoundStart: "2026-07-26T09:30:00"},
		{Code: health.TypeHRBlocks, RoundSegments: []roundSegment{{ByteOffset: 0}, {ByteOffset: 7}}},
	}}

	cases := []struct {
		name    string
		catalog Catalog
		raw     []byte
		reason  string
		offset  int
	}{
		{
			name:    "count overflow",
			catalog: activityCatalog("2026-07-26T09:30:00"),
			raw:     overflow,
			reason:  ErrCodeCountOverflow,
			offset:  0,
		},
		{
			name:    "three trailing header bytes",
			catalog: activityCatalog("2026-07-26T09:30:00"),
			raw:     trailingHeader,
			reason:  ErrCodeInvalidFraming,
			offset:  7,
		},
		{
			name:    "block spanning catalog page boundary",
			catalog: crossPageCatalog,
			raw:     crossPageRaw,
			reason:  ErrCodeCountOverflow,
			offset:  0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			batch, err := ParseBlobs(tc.catalog, map[string][]byte{
				health.TypeActivity: activityMinute(0, 72),
				health.TypeHRBlocks: tc.raw,
			}, hrWindow(start))
			if err != nil {
				t.Fatalf("ParseBlobs error = %v", err)
			}
			act := batch.Types[health.TypeActivity]
			if act.Status != statusAccepted || len(batch.Observations.HeartRate) != 1 || batch.Observations.HeartRate[0].Source != health.TypeActivity {
				t.Fatalf("0x01 sibling failed or displaced: act=%+v hr=%+v", act, batch.Observations.HeartRate)
			}
			hr57 := batch.Types[health.TypeHRBlocks]
			if hr57.Status != StatusRejected || hr57.Rows != 0 || len(hr57.Warnings) != 1 {
				t.Fatalf("0x57 = %+v, want rejected", hr57)
			}
			var parseErr *ParseError
			_, _, directErr := parseHRBlocks(tc.raw, tc.catalog, hrWindow(start))
			if !errors.As(directErr, &parseErr) || parseErr.Code != tc.reason || parseErr.ByteOffset != tc.offset {
				t.Fatalf("direct error = %v, want %s offset %d", directErr, tc.reason, tc.offset)
			}
			if got := hr57.Warnings[0].Reason; got != tc.reason {
				t.Fatalf("warning reason = %q, want %q", got, tc.reason)
			}
		})
	}
}

func TestParseBlobsCombines0x01And0x57WithoutOverwriting(t *testing.T) {
	start := time.Date(2026, 7, 26, 4, 30, 0, 0, time.UTC)
	catalog := activityCatalog("2026-07-26T10:00:00")
	batch, err := ParseBlobs(catalog, map[string][]byte{
		health.TypeHRBlocks: hrBlockFrame(start.Unix(), 2, 81, 82),
		health.TypeActivity: activityMinute(12, 74),
	}, hrWindow(start))
	if err != nil {
		t.Fatalf("ParseBlobs: %v", err)
	}
	if len(batch.Observations.HeartRate) != 3 {
		t.Fatalf("HeartRate len = %d, want 3 (1 from 0x01 + 2 from 0x57)", len(batch.Observations.HeartRate))
	}
	if batch.Observations.HeartRate[0].Source != health.TypeActivity ||
		batch.Observations.HeartRate[1].Source != health.TypeHRBlocks ||
		batch.Observations.HeartRate[2].Source != health.TypeHRBlocks {
		t.Fatalf("combined heart rate order = %+v", batch.Observations.HeartRate)
	}
}
