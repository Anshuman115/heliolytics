package integration

import (
	"encoding/hex"
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func workoutEffectFixed32(field int, bits uint32) []byte {
	out := appendUvarint(nil, uint64(field)<<3|5)
	return append(out, byte(bits), byte(bits>>8), byte(bits>>16), byte(bits>>24))
}

func workoutEffectBytes(field int, payload []byte) []byte {
	out := appendUvarint(nil, uint64(field)<<3|2)
	out = appendUvarint(out, uint64(len(payload)))
	return append(out, payload...)
}

func workoutEffectCatalogJSON(cursor, header string) []byte {
	cursorField := ""
	if cursor != "" {
		cursorField = fmt.Sprintf(`,"cursor":%q`, cursor)
	}
	segment := ""
	if header != "" {
		segment = fmt.Sprintf(`,"roundSegments":[{"byteOffset":0,"headerTime":%q}]`, header)
	}
	return fmt.Appendf(nil, `{"chunked":[{"code":"0x3B","status":"ok"%s%s}]}`, cursorField, segment)
}

func TestWorkoutEffectIngestColumnsFieldsAndCursorOnlyCoverage(t *testing.T) {
	s := newStack(t)
	at := time.Date(2026, 9, 30, 20, 0, 0, 0, time.UTC)
	epoch := at.Unix()
	aerobicBits := math.Float32bits(3.4)
	raw := protoVarint(11, 61)
	raw = append(raw, protoVarint(26, uint64(epoch))...)
	raw = append(raw, workoutEffectFixed32(8, aerobicBits)...)
	raw = append(raw, protoVarint(1, 7)...)
	raw = append(raw, workoutEffectBytes(27, []byte{0x08, 0x01})...)

	catalog := workoutEffectCatalogJSON("2026-10-01T00:00:00Z", "")
	res := s.uploadOK(t, sessionPart(t, "effect-main", at.Add(-time.Hour), at.Add(time.Hour)), catalog,
		map[string][]byte{"0x3B": raw})
	part := res.Types["0x3B"]
	if !res.Complete || part.Status != "accepted" || part.Rows != 1 || part.Flagged != 0 || part.DataThrough != nil {
		t.Fatalf("upload result = %+v", res)
	}

	coverage := s.get(t, dashboardClient, "/api/metrics/coverage", "")
	var cov struct {
		Types   map[string]*string `json:"types"`
		Cursors map[string]string  `json:"cursors"`
	}
	decodeRouteBody(t, coverage, &cov)
	if len(cov.Types) != len(health.MeasuredTypes) || cov.Cursors["0x3B"] != "2026-10-01T00:00:00Z" {
		t.Fatalf("coverage = %s", coverage.Body.String())
	}
	if _, present := cov.Types["0x3B"]; present {
		t.Fatal("0x3B must not be a measured coverage key")
	}

	for _, target := range []*stack{s, replayIntoFreshDB(t, s)} {
		want := fmt.Sprintf("%d:61:%d:true:true:61:9a995940:%d:0801:false", epoch, epoch, epoch)
		got := target.queryText(t, `SELECT extract(epoch FROM effect_time)::bigint::text || ':' ||
			recovery_min::text || ':' || end_time::text || ':' ||
			(aerobic_te = 3.4::real)::text || ':' ||
			(max_hr IS NULL AND epoc IS NULL AND vo2max IS NULL AND optimal_load_min IS NULL
			 AND optimal_load_max IS NULL AND last_valid_vo2max IS NULL
			 AND anaerobic_te IS NULL AND weekly_load IS NULL AND monthly_load IS NULL)::text || ':' ||
			(fields->'11'->0->>'varint') || ':' || (fields->'8'->0->>'hex') || ':' ||
			(fields->'26'->0->>'varint') || ':' || (fields->'27'->0->>'hex') || ':' ||
			out_of_range::text
		FROM workout_effects`)
		if got != want {
			t.Fatalf("stored row = %q, want %q", got, want)
		}
		if target.count(t, "workout_effects") != 1 {
			t.Fatal("expected one workout effect row")
		}
		if shared := target.rawHex(t, "effect-main"); shared["0x3B"] != hex.EncodeToString(raw) {
			t.Fatalf("raw = %v", shared)
		}
	}
}

func TestWorkoutEffectHeaderTimeFallback(t *testing.T) {
	s := newStack(t)
	header := time.Date(2026, 9, 30, 20, 0, 0, 0, time.UTC)
	raw := protoVarint(11, 61)
	catalog := workoutEffectCatalogJSON("", header.Format(time.RFC3339))
	res := s.uploadOK(t, sessionPart(t, "effect-header", header.Add(-time.Hour), header.Add(time.Hour)),
		catalog, map[string][]byte{"0x3B": raw})
	part := res.Types["0x3B"]
	if !res.Complete || part.Status != "accepted" || part.Rows != 1 || part.DataThrough != nil {
		t.Fatalf("upload result = %+v", res)
	}
	for _, target := range []*stack{s, replayIntoFreshDB(t, s)} {
		got := target.queryText(t, `SELECT extract(epoch FROM effect_time)::bigint::text || ':' ||
			recovery_min::text || ':' || coalesce(end_time::text, 'null') || ':' ||
			(fields ? '26')::text || ':' || out_of_range::text
		FROM workout_effects`)
		want := fmt.Sprintf("%d:61:null:false:false", header.Unix())
		if got != want {
			t.Fatalf("stored row = %q, want %q", got, want)
		}
	}
}

func TestWorkoutEffectMissingAnchorRejected(t *testing.T) {
	s := newStack(t)
	at := time.Date(2026, 9, 30, 20, 0, 0, 0, time.UTC)
	raw := protoVarint(11, 61)
	catalog := workoutEffectCatalogJSON("2026-10-01T00:00:00Z", "")
	res := s.uploadOK(t, sessionPart(t, "effect-anchor", at.Add(-time.Hour), at.Add(time.Hour)),
		catalog, map[string][]byte{"0x3B": raw})
	part := res.Types["0x3B"]
	if res.Complete || part.Status != "partial" || part.Rows != 0 || part.DataThrough != nil ||
		!slices.Contains(part.Warnings, "type_rejected key=0x3B reason=missing_anchor offset=0") {
		t.Fatalf("upload result = %+v", res)
	}
	for _, target := range []*stack{s, replayIntoFreshDB(t, s)} {
		if rawBlob := target.rawHex(t, "effect-anchor"); rawBlob["0x3B"] != hex.EncodeToString(raw) {
			t.Fatalf("raw = %v", rawBlob)
		}
		if target.count(t, "workout_effects") != 0 ||
			target.countWhere(t, "transfer_cursors", "part_key = '0x3B'") != 0 {
			t.Fatal("rejected 0x3B kept rows or advanced its cursor")
		}
	}
}

func TestWorkoutEffectTruncatedVarintPartialAndRawKept(t *testing.T) {
	s := newStack(t)
	at := time.Date(2026, 9, 30, 20, 0, 0, 0, time.UTC)
	truncated := []byte{0x58, 0x80} // field 11 varint continuation without a terminator
	catalog := workoutEffectCatalogJSON("2026-10-01T00:00:00Z", at.Format(time.RFC3339))
	res := s.uploadOK(t, sessionPart(t, "effect-truncated", at.Add(-time.Hour), at.Add(time.Hour)),
		catalog, map[string][]byte{"0x3B": truncated})
	part := res.Types["0x3B"]
	if res.Complete || part.Status != "partial" || part.Rows != 0 || part.DataThrough != nil ||
		!slices.Contains(part.Warnings, "type_rejected key=0x3B reason=malformed_protobuf offset=0") {
		t.Fatalf("upload result = %+v", res)
	}
	for _, target := range []*stack{s, replayIntoFreshDB(t, s)} {
		if rawBlob := target.rawHex(t, "effect-truncated"); rawBlob["0x3B"] != hex.EncodeToString(truncated) {
			t.Fatalf("raw = %v", rawBlob)
		}
		if target.count(t, "workout_effects") != 0 ||
			target.countWhere(t, "transfer_cursors", "part_key = '0x3B'") != 0 {
			t.Fatal("truncated 0x3B kept rows or advanced its cursor")
		}
	}
}

func TestWorkoutEffectReuploadAndObservationPrecedence(t *testing.T) {
	s := newStack(t)
	at := time.Date(2026, 9, 30, 20, 0, 0, 0, time.UTC)
	epoch := uint64(at.Unix())
	pageA := append(protoVarint(26, epoch), protoVarint(11, 61)...)
	pageB := append(protoVarint(26, epoch), protoVarint(11, 62)...)
	pageC := append(protoVarint(26, epoch), protoVarint(11, 63)...)
	catalog := workoutEffectCatalogJSON("", at.Format(time.RFC3339))

	firstSession := sessionPart(t, "effect-a", at.Add(-time.Hour), at.Add(time.Hour))
	first := s.uploadOK(t, firstSession, catalog, map[string][]byte{"0x3B": pageA})
	if retry := s.uploadOK(t, firstSession, catalog, map[string][]byte{"0x3B": pageA}); retry.Types["0x3B"].Rows != first.Types["0x3B"].Rows {
		t.Fatalf("retry = %+v, want the stored result", retry)
	}
	// A newer observation of the same page replaces the canonical row in place.
	s.uploadOK(t, sessionPart(t, "effect-b", at.Add(-time.Hour), at.Add(2*time.Hour)),
		catalog, map[string][]byte{"0x3B": pageB})
	// An older observation must not replace the newer value.
	s.uploadOK(t, sessionPart(t, "effect-c", at.Add(-time.Hour), at.Add(30*time.Minute)),
		catalog, map[string][]byte{"0x3B": pageC})
	// Re-uploading the same page under a new session adds no row.
	s.uploadOK(t, sessionPart(t, "effect-reupload", at.Add(-time.Hour), at.Add(3*time.Hour)),
		catalog, map[string][]byte{"0x3B": pageA})

	for _, target := range []*stack{s, replayIntoFreshDB(t, s)} {
		if n := target.count(t, "workout_effects"); n != 1 {
			t.Fatalf("workout_effects rows = %d, want 1", n)
		}
		got := target.queryText(t, `SELECT recovery_min::text FROM workout_effects`)
		if got != "61" {
			t.Fatalf("recovery_min = %q, want the latest observation 61", got)
		}
	}
}
