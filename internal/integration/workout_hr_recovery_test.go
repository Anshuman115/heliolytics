package integration

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"testing"
	"time"
)

// recoveryDays are three workouts on three IST days; the extra detail page
// names a track that no summary owns.
var recoveryDays = []time.Time{
	time.Date(2026, 12, 1, 2, 0, 0, 0, time.UTC),
	time.Date(2026, 12, 2, 2, 0, 0, 0, time.UTC),
	time.Date(2026, 12, 3, 2, 0, 0, 0, time.UTC),
}

const recoveryCursor = "2026-12-04T00:00:00Z"

// recoveryFixture is the byte-identical history a client re-sends: the same 0x05
// payload and the same 0x06 pages, with catalog entries that gain track ids.
type recoveryFixture struct {
	starts     []time.Time
	tracks     []uint32
	extraTrack uint32
	summaries  []byte
	offsets    []int
	detail     []byte
}

func newRecoveryFixture(t *testing.T) recoveryFixture {
	t.Helper()
	f := recoveryFixture{starts: recoveryDays}
	pages := make([][]byte, 0, len(f.starts)+1)
	for _, start := range f.starts {
		f.tracks = append(f.tracks, uint32(start.Unix()))
		f.summaries = append(f.summaries, workoutRecord(t, start, 600, 92)...)
		pages = append(pages, detailPayload(start, [2]int{0, 100}, [2]int{30000, 130}, [2]int{60000, 190}))
	}
	extra := f.starts[len(f.starts)-1].AddDate(0, 0, 7)
	f.extraTrack = uint32(extra.Unix())
	pages = append(pages, detailPayload(extra, [2]int{0, 120}))
	for _, page := range pages {
		f.offsets = append(f.offsets, len(f.detail))
		f.detail = append(f.detail, page...)
	}
	return f
}

func (f recoveryFixture) segments(withIDs bool) []map[string]any {
	segments := make([]map[string]any, 0, len(f.offsets))
	for i, offset := range f.offsets {
		segment := map[string]any{"byteOffset": offset}
		if withIDs {
			track := f.extraTrack
			if i < len(f.tracks) {
				track = f.tracks[i]
			}
			segment["workoutTrackId"] = track
		}
		segments = append(segments, segment)
	}
	return segments
}

// catalog carries both parts. Sync A is the old client: ids absent and the two
// cursors disagree. Sync B and C carry ids and one shared cursor.
func (f recoveryFixture) catalog(t *testing.T, withIDs bool, summaryCursor, detailCursor string) []byte {
	t.Helper()
	return mapCatalog(t,
		map[string]any{
			"code": "0x05", "status": "ok", "roundStart": istWallClock(f.starts[0]),
			"cursor": summaryCursor,
		},
		map[string]any{
			"code": "0x06", "status": "ok", "roundSegments": f.segments(withIDs),
			"cursor": detailCursor,
		},
	)
}

func (f recoveryFixture) detailCatalog(t *testing.T, withIDs bool) []byte {
	t.Helper()
	return mapCatalog(t, map[string]any{
		"code": "0x06", "status": "ok", "roundSegments": f.segments(withIDs),
	})
}

func (f recoveryFixture) session(t *testing.T, id string, extraHour int) []byte {
	t.Helper()
	return sessionPart(t, id, f.starts[0].Add(-time.Hour),
		f.starts[len(f.starts)-1].Add(time.Duration(2+extraHour)*time.Hour))
}

func (f recoveryFixture) blobs() map[string][]byte {
	return map[string][]byte{"0x05": f.summaries, "0x06": f.detail}
}

func (f recoveryFixture) activityID(start time.Time) string {
	return "w" + strconv.FormatInt(start.Unix(), 10)
}

type recoveryActivity struct {
	ID        string `json:"id"`
	DayKey    string `json:"dayKey"`
	HasDetail bool   `json:"hasDetail"`
}

// recoveryList returns the decoded list plus its exact body so a later sync can
// be compared byte for byte.
func recoveryList(t *testing.T, s *stack) ([]recoveryActivity, string) {
	t.Helper()
	recorder := s.get(t, dashboardClient, "/api/activities", "from=2026-12-01&to=2026-12-03")
	if recorder.Code != http.StatusOK {
		t.Fatalf("activities status %d: %s", recorder.Code, recorder.Body.String())
	}
	var body struct {
		Activities []recoveryActivity `json:"activities"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode activities: %v (%s)", err, recorder.Body.String())
	}
	return body.Activities, recorder.Body.String()
}

func recoveryDetail(t *testing.T, s *stack, id string) (activityDetailBody, string) {
	t.Helper()
	recorder := s.get(t, dashboardClient, "/api/activities/"+id, "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("activity detail %s status %d: %s", id, recorder.Code, recorder.Body.String())
	}
	var body activityDetailBody
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode activity detail: %v (%s)", err, recorder.Body.String())
	}
	return body, recorder.Body.String()
}

func assertRecoveryLinked(t *testing.T, s *stack, f recoveryFixture, wantDetail bool) {
	t.Helper()
	for _, start := range f.starts {
		body, _ := recoveryDetail(t, s, f.activityID(start))
		if body.HasDetail != wantDetail {
			t.Fatalf("detail %s hasDetail = %v, want %v", body.ID, body.HasDetail, wantDetail)
		}
		if !wantDetail {
			if len(body.Zones) != 0 {
				t.Fatalf("detail %s zones = %v, want none", body.ID, body.Zones)
			}
			// No 0x3B effect in this fixture, so the recovery figures stay null.
			if body.RecoveryHours != nil || body.HrDropBpm != nil {
				t.Fatalf("detail %s recovery = %v/%v, want null without a 0x3B effect",
					body.ID, body.RecoveryHours, body.HrDropBpm)
			}
			continue
		}
		if len(body.Zones) != 6 {
			t.Fatalf("detail %s zones = %v, want six entries", body.ID, body.Zones)
		}
		seconds := 0
		for _, zone := range body.Zones {
			seconds += zone.Sec
		}
		if seconds != 11 {
			t.Fatalf("detail %s zone seconds = %d, want 11 (5+5+1)", body.ID, seconds)
		}
	}
}

func TestWorkoutHRRecoveryByRetransfer(t *testing.T) {
	s := newStack(t)
	f := newRecoveryFixture(t)

	old := f.catalog(t, false, "2026-12-03T03:00:00Z", "2026-12-03T04:00:00Z")
	resA := s.uploadOK(t, f.session(t, "old-client", 0), old, f.blobs())
	partA := resA.Types["0x06"]
	wantA := []string{
		fmt.Sprintf("unmatched_workout_detail offset=0 count=%d", len(f.offsets)),
		markMismatchWarning,
	}
	if !resA.Complete || partA.Status != "accepted" || partA.Rows != 0 || !slices.Equal(partA.Warnings, wantA) {
		t.Fatalf("old client 0x06 = %+v, want warnings %v", partA, wantA)
	}
	if n := s.count(t, "workout_hr_samples"); n != 0 {
		t.Fatalf("old client stored %d samples, want none", n)
	}
	activities, _ := recoveryList(t, s)
	if len(activities) != len(f.starts) {
		t.Fatalf("old client activities = %+v", activities)
	}
	for i, item := range activities {
		if item.ID != f.activityID(f.starts[i]) || item.HasDetail {
			t.Fatalf("old client activity %s = %+v", item.DayKey, item)
		}
	}
	assertRecoveryLinked(t, s, f, false)
	types, cursors := coverageMarks(t, s)
	if types["0x06"] != nil || len(cursors) != 0 {
		t.Fatalf("old client coverage: 0x06=%v cursors=%v, want null and none", types["0x06"], cursors)
	}

	newCatalog := f.catalog(t, true, recoveryCursor, recoveryCursor)
	resB := s.uploadOK(t, f.session(t, "new-client-b", 1), newCatalog, f.blobs())
	partB := resB.Types["0x06"]
	wantRows := len(f.starts)*3 + 1
	wantB := fmt.Sprintf("unmatched_workout_detail offset=%d count=1", f.offsets[len(f.offsets)-1])
	if !resB.Complete || partB.Status != "accepted" || partB.Rows != wantRows || !slices.Equal(partB.Warnings, []string{wantB}) {
		t.Fatalf("retransfer 0x06 = %+v, want rows %d and warning %q", partB, wantRows, wantB)
	}
	if resB.Types["0x05"].Rows != len(f.starts) {
		t.Fatalf("retransfer 0x05 = %+v", resB.Types["0x05"])
	}
	if stored := s.count(t, "workout_hr_samples"); stored != wantRows {
		t.Fatalf("stored samples = %d, want %d (linked plus the unmatched page)", stored, wantRows)
	}
	if linked := s.countWhere(t, "workout_hr_samples", "workout_started_at IS NOT NULL"); linked != 9 {
		t.Fatalf("linked samples = %d, want 9", linked)
	}
	for _, track := range f.tracks {
		if got := s.queryText(t, `SELECT count(*)::text FROM workout_hr_samples
			WHERE track_id = $1 AND workout_started_at IS NOT NULL`, int64(track)); got != "3" {
			t.Fatalf("track %d linked samples = %s, want 3", track, got)
		}
	}
	activities, listB := recoveryList(t, s)
	if len(activities) != len(f.starts) {
		t.Fatalf("retransfer activities = %+v", activities)
	}
	for _, item := range activities {
		if !item.HasDetail {
			t.Fatalf("retransfer activity %s hasDetail = false", item.DayKey)
		}
	}
	assertRecoveryLinked(t, s, f, true)
	types, cursors = coverageMarks(t, s)
	if types["0x06"] == nil {
		t.Fatal("retransfer did not refresh 0x06 coverage")
	}
	through, err := time.Parse(time.RFC3339, *types["0x06"])
	if err != nil || !through.Equal(f.starts[len(f.starts)-1].Add(600*time.Second)) {
		t.Fatalf("0x06 dataThrough = %v (%v), want the latest detailed workout end", types["0x06"], err)
	}
	if len(cursors) != 2 || !cursors["0x05"].Equal(cursors["0x06"]) {
		t.Fatalf("cursors = %v, want one shared mark", cursors)
	}
	wantCursor, err := time.Parse(time.RFC3339, recoveryCursor)
	if err != nil || !cursors["0x05"].Equal(wantCursor) {
		t.Fatalf("cursor = %v, want %s", cursors["0x05"], recoveryCursor)
	}

	retry := s.uploadOK(t, f.session(t, "new-client-b", 1), newCatalog, f.blobs())
	if !reflect.DeepEqual(retry, resB) {
		t.Fatalf("exact retry receipt = %+v, want %+v", retry, resB)
	}

	dailyB := s.get(t, dashboardClient, "/api/daily-metrics", "from=2026-12-01&to=2026-12-03").Body.String()
	detailsB := make([]string, len(f.starts))
	for i, start := range f.starts {
		_, detailsB[i] = recoveryDetail(t, s, f.activityID(start))
	}
	resC := s.uploadOK(t, f.session(t, "new-client-c", 2), newCatalog, f.blobs())
	wantC := fmt.Sprintf("unmatched_workout_detail offset=%d count=1", f.offsets[len(f.offsets)-1])
	if part := resC.Types["0x06"]; !slices.Equal(part.Warnings, []string{wantC}) || part.Rows != wantRows {
		t.Fatalf("third sync 0x06 = %+v, want warning %q and rows %d", part, wantC, wantRows)
	}
	if stored := s.count(t, "workout_hr_samples"); stored != wantRows {
		t.Fatalf("third sync stored samples = %d, want %d", stored, wantRows)
	}
	_, listC := recoveryList(t, s)
	if listC != listB {
		t.Fatalf("third sync changed the activity list:\nB %s\nC %s", listB, listC)
	}
	for i, start := range f.starts {
		if _, body := recoveryDetail(t, s, f.activityID(start)); body != detailsB[i] {
			t.Fatalf("third sync changed detail %s:\nB %s\nC %s", start, detailsB[i], body)
		}
	}
	if dailyC := s.get(t, dashboardClient, "/api/daily-metrics", "from=2026-12-01&to=2026-12-03").Body.String(); dailyC != dailyB {
		t.Fatalf("third sync changed daily rows:\nB %s\nC %s", dailyB, dailyC)
	}
}

func TestWorkoutHRRecoveryRebuild(t *testing.T) {
	s := newStack(t)
	f := newRecoveryFixture(t)
	s.uploadOK(t, f.session(t, "rebuild-old", 0),
		f.catalog(t, false, "2026-12-03T03:00:00Z", "2026-12-03T04:00:00Z"), f.blobs())
	s.uploadOK(t, f.session(t, "rebuild-new", 1),
		f.catalog(t, true, recoveryCursor, recoveryCursor), f.blobs())

	linked := s.countWhere(t, "workout_hr_samples", "workout_started_at IS NOT NULL")
	if linked != 9 {
		t.Fatalf("linked samples before rebuild = %d, want 9", linked)
	}
	_, wantList := recoveryList(t, s)
	wantDetails := make([]string, len(f.starts))
	for i, start := range f.starts {
		_, wantDetails[i] = recoveryDetail(t, s, f.activityID(start))
	}

	target := replayIntoFreshDB(t, s)
	if got := target.countWhere(t, "workout_hr_samples", "workout_started_at IS NOT NULL"); got != linked {
		t.Fatalf("rebuilt linked samples = %d, want %d", got, linked)
	}
	if got := target.countWhere(t, "activities", "kind = 'workout' AND has_detail"); got != len(f.starts) {
		t.Fatalf("rebuilt detailed activities = %d, want %d", got, len(f.starts))
	}
	_, gotList := recoveryList(t, target)
	if gotList != wantList {
		t.Fatalf("rebuilt activity list differs:\nsource %s\nrebuild %s", wantList, gotList)
	}
	for i, start := range f.starts {
		if _, body := recoveryDetail(t, target, f.activityID(start)); body != wantDetails[i] {
			t.Fatalf("rebuilt detail %s differs:\nsource %s\nrebuild %s", start, wantDetails[i], body)
		}
	}
}

func TestWorkoutHRRecoveryIDlessPagesDoNotUnlink(t *testing.T) {
	s := newStack(t)
	f := newRecoveryFixture(t)
	s.uploadOK(t, f.session(t, "keep-old", 0),
		f.catalog(t, false, "2026-12-03T03:00:00Z", "2026-12-03T04:00:00Z"), f.blobs())
	s.uploadOK(t, f.session(t, "keep-new", 1),
		f.catalog(t, true, recoveryCursor, recoveryCursor), f.blobs())

	stored := s.count(t, "workout_hr_samples")
	_, listBefore := recoveryList(t, s)
	detailsBefore := make([]string, len(f.starts))
	for i, start := range f.starts {
		_, detailsBefore[i] = recoveryDetail(t, s, f.activityID(start))
	}

	res := s.uploadOK(t, f.session(t, "keep-legacy", 2), f.detailCatalog(t, false),
		map[string][]byte{"0x06": f.detail})
	want := fmt.Sprintf("unmatched_workout_detail offset=0 count=%d", len(f.offsets))
	part := res.Types["0x06"]
	if !res.Complete || part.Rows != 0 || !slices.Equal(part.Warnings, []string{want}) {
		t.Fatalf("id-less sync 0x06 = %+v, want warning %q", part, want)
	}
	if got := s.count(t, "workout_hr_samples"); got != stored {
		t.Fatalf("id-less sync changed stored samples = %d, want %d", got, stored)
	}
	if linked := s.countWhere(t, "workout_hr_samples", "workout_started_at IS NOT NULL"); linked != 9 {
		t.Fatalf("id-less sync changed linked samples = %d, want 9", linked)
	}
	_, listAfter := recoveryList(t, s)
	if listAfter != listBefore {
		t.Fatalf("id-less sync changed the activity list:\nbefore %s\nafter %s", listBefore, listAfter)
	}
	for i, start := range f.starts {
		if _, body := recoveryDetail(t, s, f.activityID(start)); body != detailsBefore[i] {
			t.Fatalf("id-less sync changed detail %s:\nbefore %s\nafter %s",
				start, detailsBefore[i], body)
		}
	}
	if types, _ := coverageMarks(t, s); types["0x06"] == nil {
		t.Fatal("id-less sync dropped the existing 0x06 coverage")
	}
}
