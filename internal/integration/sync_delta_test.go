package integration

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// syncCanonicalTables are the rows a sync writes apart from its own envelope.
var syncCanonicalTables = []string{
	"step_samples", "heart_rate_samples", "activity_minutes", "activity_detail_minutes",
	"hrv_samples", "daily_metrics", "daily_energy", "coverage", "transfer_cursors",
}

func syncDayKey(at time.Time) string { return at.In(istZone).Format("2006-01-02") }

func hrvRecord(at time.Time, rmssd byte) []byte {
	return append(binary.LittleEndian.AppendUint32(nil, uint32(at.Unix())), 22, rmssd)
}

// recoveryRecord frames one 0x46 block: u32 track id, u32 count, bpm bytes.
func recoveryRecord(track time.Time, samples ...byte) []byte {
	frame := make([]byte, 8+len(samples))
	binary.LittleEndian.PutUint32(frame[0:], uint32(track.Unix()))
	binary.LittleEndian.PutUint32(frame[4:], uint32(len(samples)))
	copy(frame[8:], samples)
	return frame
}

func cursorEntry(code, cursor string) map[string]any {
	return map[string]any{"code": code, "status": "ok", "cursor": cursor}
}

func assertSyncCursors(t *testing.T, s *stack, want map[string]time.Time) {
	t.Helper()
	_, got := coverageMarks(t, s)
	if len(got) != len(want) {
		t.Fatalf("transfer cursors = %v, want %v", got, want)
	}
	for key, at := range want {
		if !got[key].Equal(at) {
			t.Fatalf("cursor %s = %v, want %v (all %v)", key, got[key], at, got)
		}
	}
}

func syncCanonicalCounts(t *testing.T, s *stack) map[string]int {
	t.Helper()
	out := make(map[string]int, len(syncCanonicalTables))
	for _, table := range syncCanonicalTables {
		out[table] = s.count(t, table)
	}
	return out
}

// syncStateCounts covers every table a conflicting retry could touch. The
// nonce table is omitted because every signed request appends to it.
func syncStateCounts(t *testing.T, s *stack) map[string]int {
	t.Helper()
	out := make(map[string]int, len(appTables))
	for _, table := range appTables {
		if table == "auth_nonces" {
			continue
		}
		out[table] = s.count(t, table)
	}
	return out
}

func assertUniqueRows(t *testing.T, s *stack, table, key string) {
	t.Helper()
	got := s.queryText(t, "SELECT (count(*) = (SELECT count(*) FROM (SELECT DISTINCT "+
		key+" FROM "+table+") d))::text FROM "+table)
	if got != "true" {
		t.Fatalf("%s has duplicate rows for key %s", table, key)
	}
}

func syncNormalizedDayBody(t *testing.T, s *stack, day string) string {
	t.Helper()
	var body struct {
		Days []map[string]any `json:"days"`
	}
	decodeRouteBody(t, s.get(t, webKid, "/api/daily-metrics", "from="+day+"&to="+day), &body)
	for i := range body.Days {
		delete(body.Days[i], "updatedAt")
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("encode daily body: %v", err)
	}
	return string(encoded)
}

func syncSeriesBody(t *testing.T, s *stack, day string) string {
	t.Helper()
	recorder := s.get(t, webKid, "/api/metrics/series", "from="+day+"&to="+day)
	if recorder.Code != http.StatusOK {
		t.Fatalf("series status %d: %s", recorder.Code, recorder.Body.String())
	}
	return recorder.Body.String()
}

// TestSyncDeltaPartsAdvanceOnlyTheirOwnCursors proves one upload advances each
// accepted part's mark on its own while a rejected part keeps its seeded mark.
func TestSyncDeltaPartsAdvanceOnlyTheirOwnCursors(t *testing.T) {
	s := newStack(t)
	start := time.Date(2026, 12, 15, 6, 0, 0, 0, time.UTC)

	seedSample := start.Add(-2 * time.Hour)
	seedCursor := start.Add(-time.Hour)
	seed := s.uploadOK(t,
		sessionPart(t, "sync-delta-seed", start.Add(-3*time.Hour), start.Add(-30*time.Minute)),
		mapCatalog(t, cursorEntry("0x49", seedCursor.Format(time.RFC3339))),
		map[string][]byte{"0x49": hrvRecord(seedSample, 40)})
	if !seed.Complete {
		t.Fatalf("seed upload = %+v", seed)
	}

	activityCursor := start.Add(time.Minute)
	blocksCursor := start.Add(time.Hour)
	rejectedCursor := start.Add(3 * time.Hour)
	catalog := mapCatalog(t,
		map[string]any{"code": "0x01", "status": "ok",
			"roundStart": istWallClock(start), "cursor": activityCursor.Format(time.RFC3339)},
		cursorEntry("0x57", blocksCursor.Format(time.RFC3339)),
		cursorEntry("0x49", rejectedCursor.Format(time.RFC3339)),
	)
	truncated := append(binary.LittleEndian.AppendUint32(nil, uint32(start.Add(2*time.Hour).Unix())), 22, 50, 9)
	res := s.uploadOK(t,
		sessionPart(t, "sync-delta-parts", start.Add(-time.Minute), start.Add(4*time.Hour)),
		catalog, map[string][]byte{
			"0x01": activityMinute(70, 9),
			"0x57": hrBlockPayload(start.Add(time.Second), 1, 100),
			"0x49": truncated,
		})
	if res.Complete {
		t.Fatalf("complete = true with a rejected part: %+v", res)
	}
	if part := res.Types["0x49"]; part.Status != "partial" || part.Rows != 0 {
		t.Fatalf("0x49 = %+v, want a partial receipt", part)
	}
	if part := res.Types["0x01"]; part.Status != "accepted" {
		t.Fatalf("0x01 = %+v, want accepted", part)
	}
	if part := res.Types["0x57"]; part.Status != "accepted" {
		t.Fatalf("0x57 = %+v, want accepted", part)
	}

	assertSyncCursors(t, s, map[string]time.Time{
		"0x01": activityCursor,
		"0x57": blocksCursor,
		"0x49": seedCursor,
	})
	types, _ := coverageMarks(t, s)
	if types["0x49"] == nil || *types["0x49"] != seedSample.Format(time.RFC3339) {
		t.Fatalf("0x49 measured coverage = %v, want the seeded sample %s",
			types["0x49"], seedSample.Format(time.RFC3339))
	}
}

// TestSyncDeltaRetryIsByteIdenticalAndConflictLeavesState proves an exact
// retry replays the saved receipt and one changed byte conflicts without
// touching rows, cursors or the day.
func TestSyncDeltaRetryIsByteIdenticalAndConflictLeavesState(t *testing.T) {
	s := newStack(t)
	start := time.Date(2026, 12, 15, 6, 0, 0, 0, time.UTC)
	day := syncDayKey(start)

	session := sessionPart(t, "sync-delta-retry", start.Add(-time.Minute), start.Add(time.Hour))
	catalog := mapCatalog(t,
		map[string]any{"code": "0x01", "status": "ok",
			"roundStart": istWallClock(start), "cursor": start.Add(time.Minute).Format(time.RFC3339)},
		cursorEntry("0x57", start.Add(time.Hour).Format(time.RFC3339)),
		cursorEntry("0x49", start.Add(2*time.Hour).Format(time.RFC3339)),
	)
	blobs := map[string][]byte{
		"0x01": activityMinute(70, 11),
		"0x57": hrBlockPayload(start.Add(time.Second), 1, 100),
		"0x49": append(binary.LittleEndian.AppendUint32(nil,
			uint32(start.Add(90*time.Minute).Unix())), 22, 50, 9),
	}
	first := s.upload(t, phoneKid, session, catalog, blobs)
	if first.Code != http.StatusOK {
		t.Fatalf("first upload %d: %s", first.Code, first.Body.String())
	}
	firstBody := bytes.Clone(first.Body.Bytes())

	retry := s.upload(t, phoneKid, session, catalog, blobs)
	if retry.Code != http.StatusOK || !bytes.Equal(firstBody, retry.Body.Bytes()) {
		t.Fatalf("exact retry = %d %s, want the saved receipt %s",
			retry.Code, retry.Body.String(), firstBody)
	}

	beforeCounts := syncStateCounts(t, s)
	_, beforeCursors := coverageMarks(t, s)
	beforeDay := syncNormalizedDayBody(t, s, day)

	changed := make(map[string][]byte, len(blobs))
	for code, payload := range blobs {
		changed[code] = bytes.Clone(payload)
	}
	changed["0x01"][3] ^= 0xff

	conflict := s.upload(t, phoneKid, session, catalog, changed)
	if conflict.Code != http.StatusConflict {
		t.Fatalf("changed byte status %d, want 409: %s", conflict.Code, conflict.Body.String())
	}
	if code := errorCode(t, conflict); code != "session_conflict" {
		t.Fatalf("error code = %q, want session_conflict", code)
	}
	if after := syncStateCounts(t, s); !reflect.DeepEqual(after, beforeCounts) {
		t.Fatalf("conflict changed row counts: %v then %v", beforeCounts, after)
	}
	_, afterCursors := coverageMarks(t, s)
	if !reflect.DeepEqual(afterCursors, beforeCursors) {
		t.Fatalf("conflict changed cursors: %v then %v", beforeCursors, afterCursors)
	}
	if afterDay := syncNormalizedDayBody(t, s, day); afterDay != beforeDay {
		t.Fatalf("conflict changed the day:\n%s\nwant:\n%s", afterDay, beforeDay)
	}
}

// TestSyncDeltaInterruptedSyncMatchesCleanUpload proves a dropped sync resumed
// from the same START lands the same rows, cursors and read bodies as one
// clean upload.
func TestSyncDeltaInterruptedSyncMatchesCleanUpload(t *testing.T) {
	start := time.Date(2026, 12, 15, 6, 0, 0, 0, time.UTC)
	day := syncDayKey(start)

	minutes := make([]byte, 0, 6*8)
	for i := range 6 {
		minutes = append(minutes, activityMinute(byte(70+i), 10)...)
	}
	firstHalf := minutes[:3*8]

	fullCursor := start.Add(6 * time.Minute)
	halfCursor := start.Add(3 * time.Minute)
	blocksCursor := start.Add(8 * time.Hour)
	hrvCursor := start.Add(7 * time.Hour)
	fullCatalog := mapCatalog(t,
		map[string]any{"code": "0x01", "status": "ok",
			"roundStart": istWallClock(start), "cursor": fullCursor.Format(time.RFC3339)},
		cursorEntry("0x57", blocksCursor.Format(time.RFC3339)),
		cursorEntry("0x49", hrvCursor.Format(time.RFC3339)),
	)
	halfCatalog := mapCatalog(t,
		map[string]any{"code": "0x01", "status": "ok",
			"roundStart": istWallClock(start), "cursor": halfCursor.Format(time.RFC3339)},
	)
	block57 := hrBlockPayload(start.Add(time.Second), 1, 100)
	hrv := hrvRecord(start.Add(30*time.Minute), 42)
	fullParts := map[string][]byte{"0x01": minutes, "0x57": block57, "0x49": hrv}

	s := newStack(t)
	session1 := sessionPart(t, "sync-delta-s1", start.Add(-time.Minute), start.Add(10*time.Minute))
	halfParts := map[string][]byte{"0x01": firstHalf}
	firstS1 := s.upload(t, phoneKid, session1, halfCatalog, halfParts)
	if firstS1.Code != http.StatusOK {
		t.Fatalf("S1 status %d: %s", firstS1.Code, firstS1.Body.String())
	}
	s1Receipt := bytes.Clone(firstS1.Body.Bytes())

	session2 := sessionPart(t, "sync-delta-s2", start.Add(-time.Minute), start.Add(9*time.Hour))
	if res := s.uploadOK(t, session2, fullCatalog, fullParts); !res.Complete {
		t.Fatalf("S2 = %+v", res)
	}
	beforeRetryCounts := syncCanonicalCounts(t, s)
	beforeRetryDay := syncNormalizedDayBody(t, s, day)
	beforeRetrySeries := syncSeriesBody(t, s, day)

	resumedRetry := s.upload(t, phoneKid, session1, halfCatalog, halfParts)
	if resumedRetry.Code != http.StatusOK || !bytes.Equal(s1Receipt, resumedRetry.Body.Bytes()) {
		t.Fatalf("lost S1 receipt retry = %d %s, want %s",
			resumedRetry.Code, resumedRetry.Body.String(), s1Receipt)
	}
	if after := syncCanonicalCounts(t, s); !reflect.DeepEqual(after, beforeRetryCounts) {
		t.Fatalf("S1 retry changed rows: %v then %v", beforeRetryCounts, after)
	}
	if after := syncNormalizedDayBody(t, s, day); after != beforeRetryDay {
		t.Fatalf("S1 retry changed the day:\n%s\nwant:\n%s", after, beforeRetryDay)
	}
	if after := syncSeriesBody(t, s, day); after != beforeRetrySeries {
		t.Fatalf("S1 retry changed the series:\n%s\nwant:\n%s", after, beforeRetrySeries)
	}

	assertSyncCursors(t, s, map[string]time.Time{
		"0x01": fullCursor,
		"0x57": blocksCursor,
		"0x49": hrvCursor,
	})
	assertUniqueRows(t, s, "step_samples", "sampled_at")
	assertUniqueRows(t, s, "activity_minutes", "sampled_at")
	assertUniqueRows(t, s, "hrv_samples", "sampled_at")
	assertUniqueRows(t, s, "heart_rate_samples", "sampled_at, source")
	resumedCounts := syncCanonicalCounts(t, s)
	resumedDay := syncNormalizedDayBody(t, s, day)
	resumedSeries := syncSeriesBody(t, s, day)
	if steps := s.queryText(t, "SELECT count(*)::text FROM step_samples"); steps != "6" {
		t.Fatalf("step samples = %s, want 6 from six distinct minutes", steps)
	}
	var resumedDaily struct {
		Days []struct {
			DayKey string `json:"dayKey"`
			Steps  *int   `json:"steps"`
		} `json:"days"`
	}
	if err := json.Unmarshal([]byte(resumedDay), &resumedDaily); err != nil {
		t.Fatalf("decode resumed day: %v", err)
	}
	if len(resumedDaily.Days) != 1 || resumedDaily.Days[0].DayKey != day ||
		resumedDaily.Days[0].Steps == nil || *resumedDaily.Days[0].Steps != 60 {
		t.Fatalf("resumed day = %s, want %s with 60 steps", resumedDay, day)
	}
	if !strings.Contains(resumedSeries, `"metric":"hrv"`) || !strings.Contains(resumedSeries, `"values":[42]`) {
		t.Fatalf("resumed series = %s, want the hrv sample", resumedSeries)
	}

	clean := newStack(t)
	if res := clean.uploadOK(t,
		sessionPart(t, "sync-delta-clean", start.Add(-time.Minute), start.Add(9*time.Hour)),
		fullCatalog, fullParts); !res.Complete {
		t.Fatalf("clean upload = %+v", res)
	}
	assertSyncCursors(t, clean, map[string]time.Time{
		"0x01": fullCursor,
		"0x57": blocksCursor,
		"0x49": hrvCursor,
	})
	if cleanCounts := syncCanonicalCounts(t, clean); !reflect.DeepEqual(resumedCounts, cleanCounts) {
		t.Fatalf("resumed rows %v, clean rows %v", resumedCounts, cleanCounts)
	}
	if cleanDay := syncNormalizedDayBody(t, clean, day); resumedDay != cleanDay {
		t.Fatalf("resumed day:\n%s\nclean day:\n%s", resumedDay, cleanDay)
	}
	if cleanSeries := syncSeriesBody(t, clean, day); resumedSeries != cleanSeries {
		t.Fatalf("resumed series:\n%s\nclean series:\n%s", resumedSeries, cleanSeries)
	}
}

// TestSyncDeltaOldClientCatalogKeepsWorking serves an installed build that
// carries unequal workout cursors, no workoutTrackId and no 0x46 cursor.
func TestSyncDeltaOldClientCatalogKeepsWorking(t *testing.T) {
	s := newStack(t)
	start := time.Date(2026, 12, 15, 6, 0, 0, 0, time.UTC)
	day := syncDayKey(start)

	summaryCursor := "2026-12-15T15:32:47Z"
	detailCursor := "2026-12-15T16:33:17.960Z"
	effectCursor := "2026-12-15T17:00:00Z"
	activityCursor := start.Add(2 * time.Minute).Format(time.RFC3339)
	catalog := mapCatalog(t,
		map[string]any{"code": "0x05", "status": "ok",
			"roundStart": istWallClock(start), "cursor": summaryCursor},
		map[string]any{"code": "0x06", "status": "ok", "cursor": detailCursor},
		map[string]any{"code": "0x46", "status": "ok"},
		cursorEntry("0x3B", effectCursor),
		map[string]any{"code": "0x01", "status": "ok",
			"roundStart": istWallClock(start), "cursor": activityCursor},
	)
	res := s.uploadOK(t,
		sessionPart(t, "sync-delta-old-client", start.Add(-time.Minute), start.Add(2*time.Hour)),
		catalog, map[string][]byte{
			"0x05": workoutRecord(t, start, 600, 92),
			"0x06": detailPayload(start, [2]int{0, 100}),
			"0x46": recoveryRecord(start, 70, 68),
			"0x3B": protoVarint(26, uint64(start.Unix())),
			"0x01": activityMinute(70, 7),
		})
	if !res.Complete {
		t.Fatalf("old-client upload = %+v, want complete", res)
	}
	if part := res.Types["0x06"]; part.Status != "accepted" {
		t.Fatalf("0x06 = %+v, want accepted", part)
	}
	wantWarnings := []string{"unmatched_workout_detail offset=0 count=1", markMismatchWarning}
	if got := res.Types["0x06"].Warnings; !slices.Equal(got, wantWarnings) {
		t.Fatalf("0x06 warnings = %v, want %v", got, wantWarnings)
	}
	assertSyncCursors(t, s, map[string]time.Time{
		"0x01": mustParseInstant(t, activityCursor),
		"0x3B": mustParseInstant(t, effectCursor),
	})

	var daily struct {
		Days []struct {
			DayKey string `json:"dayKey"`
			Steps  *int   `json:"steps"`
		} `json:"days"`
	}
	decodeRouteBody(t, s.get(t, webKid, "/api/daily-metrics", "from="+day+"&to="+day), &daily)
	if len(daily.Days) != 1 || daily.Days[0].DayKey != day ||
		daily.Days[0].Steps == nil || *daily.Days[0].Steps != 7 {
		t.Fatalf("daily = %+v, want %s steps 7", daily.Days, day)
	}
}

func mustParseInstant(t *testing.T, text string) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339, text)
	if err != nil {
		t.Fatalf("parse %q: %v", text, err)
	}
	return at
}

// TestSyncDeltaPartialWorkoutPairStoresNoMark proves equal workout cursors stay
// unstated when the summary page itself is rejected.
func TestSyncDeltaPartialWorkoutPairStoresNoMark(t *testing.T) {
	s := newStack(t)
	start := time.Date(2026, 12, 15, 6, 0, 0, 0, time.UTC)

	pairCursor := start.Add(2 * time.Hour).Format(time.RFC3339)
	activityCursor := start.Add(time.Minute)
	catalog := mapCatalog(t,
		map[string]any{"code": "0x05", "status": "ok",
			"roundStart": istWallClock(start), "cursor": pairCursor},
		map[string]any{"code": "0x06", "status": "empty", "cursor": pairCursor},
		map[string]any{"code": "0x01", "status": "ok",
			"roundStart": istWallClock(start), "cursor": activityCursor.Format(time.RFC3339)},
	)
	fullRecord := workoutRecord(t, start, 600, 92)
	res := s.uploadOK(t,
		sessionPart(t, "sync-delta-partial-pair", start.Add(-time.Minute), start.Add(3*time.Hour)),
		catalog, map[string][]byte{
			"0x05": fullRecord[:len(fullRecord)-1],
			"0x01": activityMinute(70, 7),
		})
	if res.Complete {
		t.Fatalf("complete = true with a rejected 0x05: %+v", res)
	}
	if part := res.Types["0x05"]; part.Status != "partial" {
		t.Fatalf("0x05 = %+v, want partial", part)
	}
	if slices.Contains(res.Types["0x05"].Warnings, markMismatchWarning) ||
		slices.Contains(res.Warnings, markMismatchWarning) {
		t.Fatalf("rejected pair carried a mark warning: %+v", res)
	}
	assertSyncCursors(t, s, map[string]time.Time{"0x01": activityCursor})
}
