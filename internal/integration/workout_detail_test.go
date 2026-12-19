package integration

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"
)

func detailTLV(tag byte, value []byte) []byte {
	out := []byte{tag, byte(len(value))}
	return append(out, value...)
}

func detailBaseNode(millis int64) []byte {
	value := make([]byte, 12)
	copy(value, "psmh")
	binary.LittleEndian.PutUint64(value[4:], uint64(millis))
	return detailTLV(1, value)
}

func detailHRNode(offsetMillis uint16, bpm byte) []byte {
	value := make([]byte, 3)
	binary.LittleEndian.PutUint16(value, offsetMillis)
	value[2] = bpm
	return detailTLV(8, value)
}

func mapCatalog(t *testing.T, entries ...map[string]any) []byte {
	t.Helper()
	encoded, err := json.Marshal(struct {
		Chunked []map[string]any `json:"chunked"`
	}{Chunked: entries})
	if err != nil {
		t.Fatalf("encode catalog: %v", err)
	}
	return encoded
}

func detailCatalogEntry(trackID *uint32) map[string]any {
	entry := map[string]any{"code": "0x06", "status": "ok"}
	if trackID != nil {
		entry["roundSegments"] = []map[string]any{{
			"byteOffset": 0, "workoutTrackId": *trackID,
		}}
	}
	return entry
}

func workoutCatalogEntry(start time.Time) map[string]any {
	return map[string]any{"code": "0x05", "status": "ok", "roundStart": istWallClock(start)}
}

func detailPayload(start time.Time, samples ...[2]int) []byte {
	out := detailBaseNode(start.UnixMilli())
	for _, sample := range samples {
		out = append(out, detailHRNode(uint16(sample[0]), byte(sample[1]))...)
	}
	return out
}

func TestWorkoutDetailSameUploadLinksAndServesSamples(t *testing.T) {
	s := newStack(t)
	start := time.Date(2026, 6, 22, 2, 20, 16, 0, time.UTC)
	track := uint32(start.Unix())
	session := sessionPart(t, "detail-same-upload", start.Add(-time.Minute), start.Add(time.Hour))
	catalog := mapCatalog(t, workoutCatalogEntry(start), detailCatalogEntry(&track))
	payload := detailPayload(start, [2]int{0, 100}, [2]int{1000, 101}, [2]int{2000, 102})
	res := s.uploadOK(t, session, catalog, map[string][]byte{
		"0x05": workoutRecord(t, start, 600, 92),
		"0x06": payload,
	})
	part := res.Types["0x06"]
	if !res.Complete || part.Status != "accepted" || part.Rows != 3 || part.Flagged != 0 || len(part.Warnings) != 0 {
		t.Fatalf("workout detail result = %+v", res)
	}
	if got := s.queryText(t, `SELECT
		to_char(workout_started_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"') || '|' ||
		track_id::text || '|' || count(*)
	FROM workout_hr_samples
	WHERE workout_started_at IS NOT NULL
	GROUP BY workout_started_at, track_id`); got != fmt.Sprintf("%s|%d|3", start.Format(time.RFC3339), track) {
		t.Fatalf("linked samples = %s", got)
	}
	if got := s.queryText(t, "SELECT has_detail::text FROM activities WHERE kind = 'workout'"); got != "true" {
		t.Fatalf("has_detail = %s, want true", got)
	}
	if n := s.countWhere(t, "heart_rate_samples", "source = '0x06'"); n != 0 {
		t.Fatalf("heart_rate_samples carries 0x06 rows: %d", n)
	}
}

func TestWorkoutDetailSplitUploadsLinkInEitherOrder(t *testing.T) {
	start := time.Date(2026, 6, 22, 2, 20, 16, 0, time.UTC)
	track := uint32(start.Unix())

	for _, order := range []string{"summary-first", "detail-first"} {
		t.Run(order, func(t *testing.T) {
			s := newStack(t)
			summarySession := sessionPart(t, "split-summary", start.Add(-time.Minute), start.Add(10*time.Minute))
			detailSession := sessionPart(t, "split-detail", start.Add(-time.Minute), start.Add(20*time.Minute))
			summaryCatalog := mapCatalog(t, workoutCatalogEntry(start))
			detailCatalog := mapCatalog(t, detailCatalogEntry(&track))
			summary := map[string][]byte{"0x05": workoutRecord(t, start, 600, 92)}
			detail := map[string][]byte{"0x06": detailPayload(start, [2]int{0, 100}, [2]int{1000, 101})}

			uploadSummary := func() {
				s.uploadOK(t, summarySession, summaryCatalog, summary)
			}
			uploadDetail := func() {
				res := s.uploadOK(t, detailSession, detailCatalog, detail)
				part := res.Types["0x06"]
				if part.Status != "accepted" || part.Rows != 2 {
					t.Fatalf("detail upload = %+v", res)
				}
				if order == "detail-first" {
					if len(part.Warnings) != 1 || part.Warnings[0] != "unmatched_workout_detail offset=0 count=1" {
						t.Fatalf("detail-first warnings = %v, want unmatched_workout_detail", part.Warnings)
					}
				} else if len(part.Warnings) != 0 {
					t.Fatalf("summary-first warnings = %v, want none", part.Warnings)
				}
			}

			if order == "summary-first" {
				uploadSummary()
				if got := s.queryText(t, "SELECT has_detail::text FROM activities WHERE kind = 'workout'"); got != "false" {
					t.Fatalf("before detail has_detail = %s, want false", got)
				}
				uploadDetail()
			} else {
				uploadDetail()
				if linked := s.countWhere(t, "workout_hr_samples", "workout_started_at IS NOT NULL"); linked != 0 {
					t.Fatalf("unlinked samples served = %d, want 0", linked)
				}
				if stored := s.count(t, "workout_hr_samples"); stored != 2 {
					t.Fatalf("stored unlinked samples = %d, want 2", stored)
				}
				if activities := s.count(t, "activities"); activities != 0 {
					t.Fatalf("activities before summary = %d, want 0", activities)
				}
				uploadSummary()
			}
			if got := s.queryText(t, "SELECT has_detail::text FROM activities WHERE kind = 'workout'"); got != "true" {
				t.Fatalf("after both uploads has_detail = %s, want true", got)
			}
			if linked := s.countWhere(t, "workout_hr_samples", "workout_started_at IS NOT NULL"); linked != 2 {
				t.Fatalf("linked samples = %d, want 2", linked)
			}
			if got := s.queryText(t, "SELECT count(*) FROM workout_hr_samples WHERE track_id = $1", int64(track)); got != "2" {
				t.Fatalf("track rows = %s, want 2", got)
			}
		})
	}
}

func TestWorkoutDetailMultiPageLinksEachTrackID(t *testing.T) {
	s := newStack(t)
	startA := time.Date(2026, 6, 22, 2, 0, 0, 0, time.UTC)
	startB := time.Date(2026, 6, 22, 3, 0, 0, 0, time.UTC)
	trackA := uint32(startA.Unix())
	trackB := uint32(startB.Unix())
	for _, summary := range []struct {
		session string
		start   time.Time
	}{
		{"multi-a", startA},
		{"multi-b", startB},
	} {
		s.uploadOK(t, sessionPart(t, summary.session, summary.start.Add(-time.Minute), summary.start.Add(10*time.Minute)),
			mapCatalog(t, workoutCatalogEntry(summary.start)),
			map[string][]byte{"0x05": workoutRecord(t, summary.start, 600, 92)})
	}
	page1 := append(detailBaseNode(startA.UnixMilli()), detailHRNode(0, 100)...)
	page1 = append(page1, detailHRNode(1000, 101)...)
	page2 := append(detailBaseNode(startB.UnixMilli()), detailHRNode(0, 200)...)
	entry := map[string]any{
		"code":   "0x06",
		"status": "ok",
		"roundSegments": []map[string]any{
			{"byteOffset": 0, "workoutTrackId": trackA},
			{"byteOffset": len(page1), "workoutTrackId": trackB},
		},
	}
	payload := append(append([]byte{}, page1...), page2...)
	res := s.uploadOK(t, sessionPart(t, "multi-detail", startA.Add(-time.Minute), startB.Add(time.Hour)),
		mapCatalog(t, entry), map[string][]byte{"0x06": payload})
	part := res.Types["0x06"]
	if !res.Complete || part.Status != "accepted" || part.Rows != 3 || len(part.Warnings) != 0 {
		t.Fatalf("0x06 result = %+v", res)
	}
	got := s.queryStrings(t, `SELECT
		to_char(workout_started_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"') || '|' ||
		track_id::text || '|' || count(*)
	FROM workout_hr_samples
	WHERE workout_started_at IS NOT NULL
	GROUP BY workout_started_at, track_id
	ORDER BY workout_started_at`)
	want := []string{
		fmt.Sprintf("%s|%d|2", startA.Format(time.RFC3339), trackA),
		fmt.Sprintf("%s|%d|1", startB.Format(time.RFC3339), trackB),
	}
	if !slices.Equal(got, want) {
		t.Fatalf("linked samples = %s, want %s", got, want)
	}
	if n := s.countWhere(t, "activities", "kind = 'workout' AND has_detail"); n != 2 {
		t.Fatalf("detailed activities = %d, want 2", n)
	}
}

func TestWorkoutDetailSummaryWithoutTrackUnlinksSamples(t *testing.T) {
	s := newStack(t)
	start := time.Date(2026, 6, 22, 2, 20, 16, 0, time.UTC)
	track := uint32(start.Unix())
	first := sessionPart(t, "detail-owner", start.Add(-time.Minute), start.Add(10*time.Minute))
	res := s.uploadOK(t, first,
		mapCatalog(t, workoutCatalogEntry(start), detailCatalogEntry(&track)),
		map[string][]byte{
			"0x05": workoutRecord(t, start, 60, 92),
			"0x06": detailPayload(start, [2]int{0, 100}, [2]int{1000, 101}),
		})
	if part := res.Types["0x06"]; part.Rows != 2 || len(part.Warnings) != 0 {
		t.Fatalf("detailed upload = %+v", res)
	}
	if linked := s.countWhere(t, "workout_hr_samples", "workout_started_at IS NOT NULL"); linked != 2 {
		t.Fatalf("linked samples = %d, want 2", linked)
	}

	var buffer bytes.Buffer
	buffer.Write([]byte{0x0a, 0x03, 0x32, 0x2e, 0x31})
	writeProtoMessage(&buffer, 7, protoVarint(1, 60))
	writeProtoVarint(&buffer, 3, 92)
	replacement := sessionPart(t, "detail-replacement", start.Add(-time.Minute), start.Add(20*time.Minute))
	s.uploadOK(t, replacement,
		mapCatalog(t, workoutCatalogEntry(start)),
		map[string][]byte{"0x05": buffer.Bytes()})
	if got := s.queryText(t, `SELECT coalesce(track_id::text, 'null') || '|' || has_detail::text
		FROM activities WHERE kind = 'workout' AND started_at = $1`, start); got != "null|false" {
		t.Fatalf("replacement workout = %s, want null|false", got)
	}
	if linked := s.countWhere(t, "workout_hr_samples", "workout_started_at IS NOT NULL"); linked != 0 {
		t.Fatalf("linked samples after replacement = %d, want 0", linked)
	}
	if stored := s.count(t, "workout_hr_samples"); stored != 2 {
		t.Fatalf("stored samples = %d, want 2", stored)
	}
}

func TestWorkoutDetailUnlinkedPageWarnsAndServesNothing(t *testing.T) {
	start := time.Date(2026, 6, 22, 2, 20, 16, 0, time.UTC)
	session := sessionPart(t, "detail-unlinked", start.Add(-time.Minute), start.Add(time.Hour))
	payload := detailPayload(start, [2]int{0, 100}, [2]int{1000, 101})

	t.Run("no workoutTrackId", func(t *testing.T) {
		s := newStack(t)
		res := s.uploadOK(t, session, mapCatalog(t, detailCatalogEntry(nil)), map[string][]byte{"0x06": payload})
		part := res.Types["0x06"]
		if !res.Complete || part.Status != "accepted" || part.Rows != 0 || part.Dropped != 2 ||
			len(part.Warnings) != 1 || part.Warnings[0] != "unmatched_workout_detail offset=0 count=1" {
			t.Fatalf("0x06 result = %+v", part)
		}
		if stored := s.count(t, "workout_hr_samples"); stored != 0 {
			t.Fatalf("samples without an id = %d, want 0", stored)
		}
		if activities := s.count(t, "activities"); activities != 0 {
			t.Fatalf("activities = %d, want 0", activities)
		}
	})

	t.Run("id matches no workout", func(t *testing.T) {
		s := newStack(t)
		track := uint32(start.Unix())
		res := s.uploadOK(t, session, mapCatalog(t, detailCatalogEntry(&track)), map[string][]byte{"0x06": payload})
		part := res.Types["0x06"]
		if !res.Complete || part.Status != "accepted" || part.Rows != 2 ||
			len(part.Warnings) != 1 || part.Warnings[0] != "unmatched_workout_detail offset=0 count=1" {
			t.Fatalf("0x06 result = %+v", part)
		}
		if linked := s.countWhere(t, "workout_hr_samples", "workout_started_at IS NOT NULL"); linked != 0 {
			t.Fatalf("linked samples = %d, want 0", linked)
		}
		if stored := s.count(t, "workout_hr_samples"); stored != 2 {
			t.Fatalf("stored unlinked samples = %d, want 2", stored)
		}
		if activities := s.count(t, "activities"); activities != 0 {
			t.Fatalf("activities = %d, want 0", activities)
		}
	})
}

func TestWorkoutDetailTruncatedTag8RejectsOnlyDetail(t *testing.T) {
	s := newStack(t)
	start := time.Date(2026, 6, 22, 2, 20, 16, 0, time.UTC)
	track := uint32(start.Unix())
	session := sessionPart(t, "detail-truncated", start.Add(-time.Minute), start.Add(time.Hour))
	catalog := mapCatalog(t, workoutCatalogEntry(start), detailCatalogEntry(&track))
	base := detailBaseNode(start.UnixMilli())
	broken := append(append([]byte{}, base...), 0x08, 0x03, 0x00, 0x01)
	res := s.uploadOK(t, session, catalog, map[string][]byte{
		"0x05": workoutRecord(t, start, 600, 92),
		"0x06": broken,
	})
	bad := res.Types["0x06"]
	want := fmt.Sprintf("type_rejected key=0x06 reason=invalid_framing offset=%d", len(base))
	if res.Complete || bad.Status != "partial" || bad.Rows != 0 || bad.Dropped != 0 ||
		len(bad.Warnings) != 1 || bad.Warnings[0] != want {
		t.Fatalf("truncated 0x06 = %+v warning want %q", bad, want)
	}
	if raw := s.rawHex(t, "detail-truncated"); raw["0x06"] != fmt.Sprintf("%x", broken) {
		t.Fatal("truncated 0x06 bytes were not kept raw")
	}
	if good := res.Types["0x05"]; good.Status != "accepted" || good.Rows != 1 {
		t.Fatalf("sibling 0x05 = %+v", good)
	}
	if n := s.count(t, "workout_hr_samples"); n != 0 {
		t.Fatalf("workout_hr_samples = %d, want 0", n)
	}
	if got := s.queryText(t, "SELECT has_detail::text FROM activities WHERE kind = 'workout'"); got != "false" {
		t.Fatalf("has_detail = %s, want false", got)
	}
}

func TestWorkoutDetailKeepsSamplesAfterExerciseEnd(t *testing.T) {
	s := newStack(t)
	start := time.Date(2026, 6, 22, 2, 20, 16, 0, time.UTC)
	track := uint32(start.Unix())
	session := sessionPart(t, "detail-after-end", start.Add(-time.Minute), start.Add(time.Hour))
	catalog := mapCatalog(t, workoutCatalogEntry(start), detailCatalogEntry(&track))
	payload := detailPayload(start, [2]int{59000, 120}, [2]int{62000, 121})
	s.uploadOK(t, session, catalog, map[string][]byte{
		"0x05": workoutRecord(t, start, 60, 92),
		"0x06": payload,
	})
	got := s.queryStrings(t, `SELECT extract(epoch FROM sampled_at)::bigint::text || ':' || bpm::text
		FROM workout_hr_samples
		WHERE workout_started_at IS NOT NULL
		ORDER BY sampled_at`)
	want := []string{
		fmt.Sprintf("%d:120", start.Add(59*time.Second).Unix()),
		fmt.Sprintf("%d:121", start.Add(62*time.Second).Unix()),
	}
	if !slices.Equal(got, want) {
		t.Fatalf("samples = %v, want %v", got, want)
	}
	if n := s.countWhere(t, "workout_hr_samples", "workout_started_at IS NOT NULL"); n != 2 {
		t.Fatalf("linked samples = %d, want 2", n)
	}
}
