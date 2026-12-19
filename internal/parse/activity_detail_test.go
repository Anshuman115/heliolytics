package parse

import (
	"encoding/binary"
	"fmt"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func activityDetailRecord(version, distanceType, floors, run, fatBurn, stand, walk, sit, steps, calories byte, distanceCm uint16) []byte {
	raw := make([]byte, activityDetailStride)
	raw[0] = version
	raw[1] = distanceType
	raw[2] = floors
	raw[3] = run
	raw[4] = fatBurn
	raw[5] = stand
	raw[6] = walk
	raw[7] = sit
	raw[8] = steps
	raw[9] = calories
	binary.LittleEndian.PutUint16(raw[10:], distanceCm)
	return raw
}

func TestActivityDetailMinuteValues(t *testing.T) {
	now := time.Date(2026, 7, 26, 12, 0, 0, 0, time.UTC)
	first := activityDetailRecord(1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 0x1234)
	second := activityDetailRecord(1, 0, 20, 0, 0, 1, 2, 3, 40, 250, 0xFFFF)
	catalog := Catalog{Chunked: []catalogEntry{{
		Code:       health.TypeActivityDetail,
		RoundStart: "2026-07-25T23:00:00",
		RoundSegments: []roundSegment{
			{ByteOffset: 0, HeaderTime: "2026-07-26T00:00:00Z"},
			{ByteOffset: 12, HeaderTime: "2026-07-26T00:01:00Z"},
		},
	}}}
	batch, err := ParseBlobs(catalog, map[string][]byte{
		health.TypeActivityDetail: append(first, second...),
	}, Window{Now: now})
	if err != nil {
		t.Fatalf("parse 0x58: %v", err)
	}
	result := batch.Types[health.TypeActivityDetail]
	if result.Status != statusAccepted || result.Rows != 2 || result.Flagged != 0 {
		t.Fatalf("result = %+v, want two accepted minutes", result)
	}
	if result.ProcessedThrough == nil || !result.ProcessedThrough.Equal(time.Date(2026, 7, 26, 0, 1, 0, 0, time.UTC)) {
		t.Fatalf("processed through = %v, want 00:01Z", result.ProcessedThrough)
	}
	rows := batch.Observations.ActivityDetail
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	wantFirst := health.ActivityDetailMinute{
		At: time.Date(2026, 7, 26, 0, 0, 0, 0, time.UTC), Version: 1, DistanceType: 2,
		Floors: 3, Run: 4, FatBurn: 5, Stand: 6, Walk: 7, Sit: 8, Steps: 9,
		Calories: 10, DistanceCm: 0x1234,
	}
	if rows[0] != wantFirst {
		t.Fatalf("first minute = %+v, want %+v", rows[0], wantFirst)
	}
	if !rows[1].At.Equal(time.Date(2026, 7, 26, 0, 1, 0, 0, time.UTC)) || rows[1].Floors != 20 ||
		rows[1].DistanceCm != 0xFFFF || rows[1].Blank {
		t.Fatalf("second minute = %+v", rows[1])
	}
}

func TestActivityDetailMinuteBoundariesAndBlank(t *testing.T) {
	now := time.Date(2026, 7, 26, 12, 0, 0, 0, time.UTC)
	raw := append(
		activityDetailRecord(1, 0, 7, 0, 0, 0, 0, 0, 0, 0, 0),
		activityDetailRecord(1, 0, 8, 0, 0, 0, 0, 0, 0, 0, 0)...,
	)
	raw = append(raw,
		activityDetailRecord(1, 0, 9, 0, 0, 0, 0, 0, 0, 0, 0)...)
	raw = append(raw,
		activityDetailRecord(0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFFFF)...)
	catalog := Catalog{Chunked: []catalogEntry{{
		Code: health.TypeActivityDetail,
		RoundSegments: []roundSegment{{
			ByteOffset: 0, HeaderTime: "2023-12-31T23:58:00Z",
		}},
	}}}
	batch, err := ParseBlobs(catalog, map[string][]byte{health.TypeActivityDetail: raw}, Window{Now: now})
	if err != nil {
		t.Fatalf("parse 0x58: %v", err)
	}
	rows := batch.Observations.ActivityDetail
	if len(rows) != 4 {
		t.Fatalf("rows = %d, want 4", len(rows))
	}
	for i, want := range []struct {
		at     time.Time
		floors int
		blank  bool
		flag   bool
	}{
		{time.Date(2023, 12, 31, 23, 58, 0, 0, time.UTC), 7, false, true},
		{time.Date(2023, 12, 31, 23, 59, 0, 0, time.UTC), 8, false, true},
		{time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC), 9, false, false},
		{time.Date(2024, 1, 1, 0, 1, 0, 0, time.UTC), 255, true, false},
	} {
		row := rows[i]
		if !row.At.Equal(want.at) || row.Floors != want.floors || row.Blank != want.blank || row.OutOfRange != want.flag {
			t.Fatalf("row %d = %+v, want %+v", i, row, want)
		}
	}
	result := batch.Types[health.TypeActivityDetail]
	if result.Status != statusAccepted || result.Rows != 1 || result.Flagged != 3 || result.Dropped != 0 {
		t.Fatalf("result = %+v, want 1 eligible and 3 flagged", result)
	}
	if result.ProcessedThrough == nil || !result.ProcessedThrough.Equal(time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("processed through = %v, want the 2024 boundary minute", result.ProcessedThrough)
	}
}

func TestActivityDetailMinuteFutureIsKept(t *testing.T) {
	now := time.Date(2026, 7, 26, 12, 0, 0, 0, time.UTC)
	future := time.Date(2026, 7, 26, 23, 59, 0, 0, time.UTC)
	catalog := Catalog{Chunked: []catalogEntry{{
		Code:          health.TypeActivityDetail,
		RoundSegments: []roundSegment{{ByteOffset: 0, HeaderTime: future.Format(time.RFC3339)}},
	}}}
	raw := activityDetailRecord(1, 0, 5, 0, 0, 0, 0, 0, 0, 0, 0)
	batch, err := ParseBlobs(catalog, map[string][]byte{health.TypeActivityDetail: raw}, Window{Now: now})
	if err != nil {
		t.Fatalf("parse 0x58: %v", err)
	}
	if rows := batch.Observations.ActivityDetail; len(rows) != 1 || rows[0].OutOfRange || batch.Types[health.TypeActivityDetail].Rows != 1 {
		t.Fatalf("future minute = %+v, want kept without an upper bound", rows)
	}
}

func TestActivityDetailPageFragmentRejectsOnlyFloors(t *testing.T) {
	at := time.Date(2026, 7, 26, 6, 0, 0, 0, time.UTC)
	raw := append(activityDetailRecord(1, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0), 0x01)
	catalog := Catalog{Chunked: []catalogEntry{{
		Code:          health.TypeActivityDetail,
		RoundSegments: []roundSegment{{ByteOffset: 0, HeaderTime: at.Format(time.RFC3339)}},
	}}}
	respiration := scalarRecord(at.Unix(), 22, 15, 8)
	batch, err := ParseBlobs(catalog, map[string][]byte{
		health.TypeActivityDetail: raw,
		health.TypeRespiration:    respiration,
	}, Window{Now: at.Add(time.Hour)})
	if err != nil {
		t.Fatalf("parse blobs: %v", err)
	}
	result := batch.Types[health.TypeActivityDetail]
	want := fmt.Sprintf("type_rejected key=%s reason=invalid_framing offset=12", health.TypeActivityDetail)
	if result.Status != StatusRejected || result.Rows != 0 || len(result.Warnings) != 1 ||
		result.Warnings[0].String() != want || len(batch.Observations.ActivityDetail) != 0 {
		t.Fatalf("fragment = %+v, want %q with no rows", result, want)
	}
	sibling := batch.Types[health.TypeRespiration]
	if sibling.Status != statusAccepted || sibling.Rows != 1 || len(batch.Observations.Resp) != 1 {
		t.Fatalf("sibling = %+v rows=%d", sibling, len(batch.Observations.Resp))
	}
}

func TestActivityDetailMissingAnchorRejectsType(t *testing.T) {
	batch, err := ParseBlobs(Catalog{}, map[string][]byte{
		health.TypeActivityDetail: make([]byte, activityDetailStride),
	}, catalogWindow())
	if err != nil {
		t.Fatalf("parse blobs: %v", err)
	}
	result := batch.Types[health.TypeActivityDetail]
	if result.Status != StatusRejected || len(result.Warnings) != 1 ||
		result.Warnings[0].Reason != ErrCodeMissingAnchor {
		t.Fatalf("missing anchor = %+v, want missing_anchor rejection", result)
	}
}
