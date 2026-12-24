package integration

import (
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/ingest"
)

const markMismatchWarning = "workout_mark_mismatch offset=0 count=1"

func coverageMarks(t *testing.T, s *stack) (map[string]*string, map[string]time.Time) {
	t.Helper()
	response := s.get(t, dashboardClient, "/api/metrics/coverage", "")
	if response.Code != http.StatusOK {
		t.Fatalf("coverage status %d: %s", response.Code, response.Body.String())
	}
	var body struct {
		Types   map[string]*string `json:"types"`
		Cursors map[string]string  `json:"cursors"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode coverage: %v", err)
	}
	cursors := make(map[string]time.Time, len(body.Cursors))
	for key, text := range body.Cursors {
		at, err := time.Parse(time.RFC3339Nano, text)
		if err != nil {
			t.Fatalf("coverage cursor %s = %q: %v", key, text, err)
		}
		cursors[key] = at
	}
	return body.Types, cursors
}

// assertMarkWarning checks the mismatch warning sorts last, after any
// pre-existing unmatched_workout_detail warning the page still carries.
func assertMarkWarning(t *testing.T, res ingest.Result, codes ...string) {
	t.Helper()
	for _, code := range codes {
		warnings := res.Types[code].Warnings
		if len(warnings) == 0 || warnings[len(warnings)-1] != markMismatchWarning {
			t.Fatalf("%s warnings = %v, want %q", code, warnings, markMismatchWarning)
		}
		for _, earlier := range warnings[:len(warnings)-1] {
			if earlier != "unmatched_workout_detail offset=0 count=1" {
				t.Fatalf("%s warnings = %v, want only unmatched_workout_detail before the mark", code, warnings)
			}
		}
	}
}

func assertNoMarkWarning(t *testing.T, res ingest.Result) {
	t.Helper()
	for _, code := range []string{"0x05", "0x06"} {
		if warnings := res.Types[code].Warnings; len(warnings) != 0 {
			t.Fatalf("%s warnings = %v, want none", code, warnings)
		}
	}
}

func TestWorkoutMarkEqualPairAdvancesAndNeverLowers(t *testing.T) {
	s := newStack(t)
	start := time.Date(2026, 12, 10, 2, 0, 0, 0, time.UTC)
	cursor := start.Add(time.Hour)
	session := sessionPart(t, "equal-pair", start.Add(-time.Hour), start.Add(2*time.Hour))
	catalog := mapCatalog(t,
		map[string]any{"code": "0x05", "status": "ok", "cursor": cursor.Format(time.RFC3339)},
		map[string]any{"code": "0x06", "status": "empty", "cursor": cursor.Format(time.RFC3339)},
	)
	res := s.uploadOK(t, session, catalog, map[string][]byte{
		"0x05": workoutRecord(t, start, 600, 92),
	})
	if !res.Complete {
		t.Fatalf("complete = false: %+v", res)
	}
	assertNoMarkWarning(t, res)
	types, cursors := coverageMarks(t, s)
	if len(cursors) != 2 || !cursors["0x05"].Equal(cursor) || !cursors["0x06"].Equal(cursor) {
		t.Fatalf("cursors = %v, want both at %s", cursors, cursor)
	}
	if types["0x06"] != nil {
		t.Fatalf("types[0x06] = %v, want null without linked samples", *types["0x06"])
	}

	older := start.Add(-48 * time.Hour)
	olderSession := sessionPart(t, "equal-pair-older", older.Add(-time.Hour), start)
	olderCatalog := mapCatalog(t,
		map[string]any{"code": "0x05", "status": "ok", "cursor": older.Add(time.Hour).Format(time.RFC3339)},
		map[string]any{"code": "0x06", "status": "empty", "cursor": older.Add(time.Hour).Format(time.RFC3339)},
	)
	olderRes := s.uploadOK(t, olderSession, olderCatalog, map[string][]byte{
		"0x05": workoutRecord(t, older, 600, 92),
	})
	assertNoMarkWarning(t, olderRes)
	if _, cursors = coverageMarks(t, s); len(cursors) != 2 ||
		!cursors["0x05"].Equal(cursor) || !cursors["0x06"].Equal(cursor) {
		t.Fatalf("older pair lowered the marks: %v, want %s", cursors, cursor)
	}
}

func TestWorkoutMarkMismatchKeepsPairUnstored(t *testing.T) {
	s := newStack(t)
	start := time.Date(2026, 12, 14, 2, 0, 0, 0, time.UTC)
	const summaryCursor = "2026-12-15T15:32:47.000Z"
	const detailCursor = "2026-12-15T16:33:17.960Z"
	session := sessionPart(t, "mismatch-pair", start.Add(-time.Hour), start.Add(2*time.Hour))
	catalog := mapCatalog(t,
		map[string]any{"code": "0x05", "status": "ok", "cursor": summaryCursor},
		map[string]any{"code": "0x06", "status": "ok", "cursor": detailCursor},
		map[string]any{"code": "0x57", "status": "ok", "cursor": detailCursor},
	)
	blobs := map[string][]byte{
		"0x05": workoutRecord(t, start, 600, 92),
		"0x06": detailPayload(start, [2]int{0, 100}, [2]int{1000, 101}),
		"0x57": hrBlockPayload(start.Add(time.Second), 2, 80, 81),
	}
	res := s.uploadOK(t, session, catalog, blobs)
	if !res.Complete || res.Types["0x06"].Status != "accepted" {
		t.Fatalf("upload = %+v", res)
	}
	assertMarkWarning(t, res, "0x05", "0x06")
	if !slices.Contains(res.Types["0x06"].Warnings, "unmatched_workout_detail offset=0 count=1") {
		t.Fatalf("0x06 warnings = %v, want unmatched_workout_detail kept", res.Types["0x06"].Warnings)
	}

	if got := s.queryText(t, `SELECT coalesce(string_agg(part_key || '=' ||
		to_char(next_start AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), ',' ORDER BY part_key), '')
		FROM transfer_cursors`); got != "0x57=2026-12-15T16:33:17Z" {
		t.Fatalf("transfer cursors = %q, want only the 0x57 mark", got)
	}
	types, cursors := coverageMarks(t, s)
	wantCursor, err := time.Parse(time.RFC3339, detailCursor)
	if err != nil {
		t.Fatal(err)
	}
	if len(cursors) != 1 || !cursors["0x57"].Equal(wantCursor) {
		t.Fatalf("coverage cursors = %v, want only 0x57 at %s", cursors, detailCursor)
	}
	if types["0x06"] != nil {
		t.Fatalf("types[0x06] = %v, want null without linked samples", *types["0x06"])
	}

	retry := s.uploadOK(t, session, catalog, blobs)
	if !reflect.DeepEqual(retry, res) {
		t.Fatalf("retry receipt = %+v, want %+v", retry, res)
	}
	assertMarkWarning(t, retry, "0x05", "0x06")
	if s.count(t, "sync_sessions") != 1 || s.count(t, "workout_hr_samples") != 0 {
		t.Fatalf("retry changed rows: sessions=%d samples=%d",
			s.count(t, "sync_sessions"), s.count(t, "workout_hr_samples"))
	}
}

func TestWorkoutMarkOneSidedCursorStoresNothing(t *testing.T) {
	start := time.Date(2026, 12, 14, 2, 0, 0, 0, time.UTC)
	const cursor = "2026-12-15T15:32:47.000Z"
	for _, side := range []string{"summary", "detail"} {
		t.Run(side, func(t *testing.T) {
			s := newStack(t)
			summary := map[string]any{"code": "0x05", "status": "ok"}
			detail := map[string]any{"code": "0x06", "status": "ok"}
			if side == "summary" {
				summary["cursor"] = cursor
			} else {
				detail["cursor"] = cursor
			}
			catalog := mapCatalog(t, summary, detail)
			res := s.uploadOK(t, sessionPart(t, "one-sided", start.Add(-time.Hour), start.Add(2*time.Hour)),
				catalog, map[string][]byte{
					"0x05": workoutRecord(t, start, 600, 92),
					"0x06": detailPayload(start, [2]int{0, 100}),
				})
			assertMarkWarning(t, res, "0x05", "0x06")
			if n := s.count(t, "transfer_cursors"); n != 0 {
				t.Fatalf("transfer cursors = %d rows, want none", n)
			}
		})
	}
}
