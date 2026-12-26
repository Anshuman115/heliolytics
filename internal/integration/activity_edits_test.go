package integration

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/auth"
	"github.com/Anshuman115/heliolytics/internal/health"
)

type activityRowJSON struct {
	ID           string   `json:"id"`
	Kind         string   `json:"kind"`
	DayKey       string   `json:"dayKey"`
	StartedAt    string   `json:"startedAt"`
	EndedAt      string   `json:"endedAt"`
	DurationSec  int      `json:"durationSec"`
	SportType    int      `json:"sportType"`
	SportName    string   `json:"sportName"`
	SportID      *string  `json:"sportId"`
	Calories     *int     `json:"calories"`
	AvgHr        *int     `json:"avgHr"`
	MaxHr        *int     `json:"maxHr"`
	MinHr        *int     `json:"minHr"`
	Steps        *int     `json:"steps"`
	DistanceM    *float64 `json:"distanceM"`
	HasDetail    bool     `json:"hasDetail"`
	Auto         *bool    `json:"auto"`
	TrainingLoad *float64 `json:"trainingLoad"`
	LoadVsUsual  *float64 `json:"loadVsUsual"`
}

type suggestionRowJSON struct {
	ID      string  `json:"id"`
	Start   string  `json:"start"`
	End     string  `json:"end"`
	SportID *string `json:"sportId"`
}

func activityList(t *testing.T, s *stack, client auth.Client, day string) []activityRowJSON {
	t.Helper()
	rec := s.get(t, client, "/api/activities", "from="+day+"&to="+day)
	if rec.Code != http.StatusOK {
		t.Fatalf("activities status %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Activities []activityRowJSON `json:"activities"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode activities %q: %v", rec.Body.String(), err)
	}
	return body.Activities
}

func patchActivity(t *testing.T, s *stack, client auth.Client, id, body string) *httptest.ResponseRecorder {
	t.Helper()
	return s.serve(s.newRequest(t, client, http.MethodPatch, "/api/activities/"+id, "",
		[]byte(body), "application/json"))
}

func deleteActivity(t *testing.T, s *stack, client auth.Client, id string) *httptest.ResponseRecorder {
	t.Helper()
	return s.serve(s.newRequest(t, client, http.MethodDelete, "/api/activities/"+id, "", nil, ""))
}

func restoreActivity(t *testing.T, s *stack, client auth.Client, id string) *httptest.ResponseRecorder {
	t.Helper()
	return s.serve(s.newRequest(t, client, http.MethodPost, "/api/activities/"+id+"/restore", "", nil, ""))
}

func keepActivity(t *testing.T, s *stack, client auth.Client, id string) *httptest.ResponseRecorder {
	t.Helper()
	return s.serve(s.newRequest(t, client, http.MethodPost, "/api/activities/"+id+"/keep", "", nil, ""))
}

func dismissSuggestion(t *testing.T, s *stack, client auth.Client, id string) *httptest.ResponseRecorder {
	t.Helper()
	return s.serve(s.newRequest(t, client, http.MethodPost, "/api/workout-suggestions/"+id+"/dismiss", "", nil, ""))
}

func postActivity(t *testing.T, s *stack, client auth.Client, fields map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(fields)
	if err != nil {
		t.Fatalf("marshal activity body: %v", err)
	}
	return s.serve(s.newRequest(t, client, http.MethodPost, "/api/activities", "", body, "application/json"))
}

func errorMessage(t *testing.T, recorder *httptest.ResponseRecorder) string {
	t.Helper()
	var envelope struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode error %q: %v", recorder.Body.String(), err)
	}
	if envelope.Error.Message == "" {
		t.Fatalf("error has empty message: %s", recorder.Body.String())
	}
	return envelope.Error.Message
}

func activityByID(t *testing.T, rows []activityRowJSON, id string) (activityRowJSON, bool) {
	t.Helper()
	for _, row := range rows {
		if row.ID == id {
			return row, true
		}
	}
	return activityRowJSON{}, false
}

func suggestionsList(t *testing.T, s *stack, client auth.Client) []suggestionRowJSON {
	t.Helper()
	rec := s.get(t, client, "/api/workout-suggestions", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("workout-suggestions status %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Suggestions []suggestionRowJSON `json:"suggestions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode suggestions %q: %v", rec.Body.String(), err)
	}
	return body.Suggestions
}

func putEnergyProfile(t *testing.T, s *stack) {
	t.Helper()
	rec := s.serve(s.newRequest(t, appClient, http.MethodPut, "/api/profile", "",
		[]byte(`{"birthDate":"1996-01-01","sex":"male","heightCm":175,"weightKg":70}`), "application/json"))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("PUT profile status %d: %s", rec.Code, rec.Body.String())
	}
}

func TestActivityOverlayTrimDeleteRestoreChangesListCaloriesAndRebuild(t *testing.T) {
	s := newStack(t)
	day := health.Day(2026, 12, 6)
	dayKey := "2026-12-06"
	seedWorkoutProfileAndRest(t, s, day)
	started := day.Add(10 * time.Hour)
	const clientID = "w_activity_overlay"
	reply := workoutReply(t, s, workoutBody(t, map[string]any{
		"clientId": clientID, "sportId": "run", "sportFamily": "distance",
		"state": "finished", "startedAt": started.Format(time.RFC3339),
		"endedAt": started.Add(30 * time.Minute).Format(time.RFC3339),
		"samples": workoutHRSamples(started, 30, 150),
	}), clientID)
	id := reply["id"].(string)

	beforeList := activityList(t, s, dashboardClient, dayKey)
	if len(beforeList) != 1 || beforeList[0].ID != id || beforeList[0].StartedAt != formatUTC(started) ||
		beforeList[0].EndedAt != formatUTC(started.Add(30*time.Minute)) || beforeList[0].DurationSec != 1800 {
		t.Fatalf("initial activities = %+v", beforeList)
	}
	beforeKcal := dailyCalories(t, s, dayKey, dayKey)[dayKey]
	if beforeKcal == nil || *beforeKcal <= 0 {
		t.Fatalf("initial dayCaloriesKcal = %v, want positive", beforeKcal)
	}

	trimStart := started.Add(5 * time.Minute)
	trimEnd := started.Add(25 * time.Minute)
	trimBody := fmt.Sprintf(`{"start":%q,"end":%q}`,
		trimStart.Format(time.RFC3339), trimEnd.Format(time.RFC3339))
	rec := patchActivity(t, s, appClient, id, trimBody)
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("PATCH trim status %d body %q", rec.Code, rec.Body.String())
	}
	if again := patchActivity(t, s, appClient, id, trimBody); again.Code != http.StatusNoContent {
		t.Fatalf("repeated PATCH status %d: %s", again.Code, again.Body.String())
	}
	trimmedList := activityList(t, s, dashboardClient, dayKey)
	trimmedRow, ok := activityByID(t, trimmedList, id)
	if !ok || trimmedRow.StartedAt != formatUTC(trimStart) || trimmedRow.EndedAt != formatUTC(trimEnd) ||
		trimmedRow.DurationSec != 1200 || trimmedRow.DayKey != dayKey || trimmedRow.Kind != "workout" {
		t.Fatalf("trimmed activities = %+v", trimmedList)
	}
	trimmedKcal := dailyCalories(t, s, dayKey, dayKey)[dayKey]
	if trimmedKcal == nil || *trimmedKcal == *beforeKcal {
		t.Fatalf("trimmed dayCaloriesKcal = %v, want changed from %d", trimmedKcal, *beforeKcal)
	}

	badBounds := []string{
		fmt.Sprintf(`{"start":%q,"end":%q}`, started.Add(-time.Minute).Format(time.RFC3339), trimEnd.Format(time.RFC3339)),
		fmt.Sprintf(`{"start":%q,"end":%q}`, trimStart.Format(time.RFC3339), started.Add(31*time.Minute).Format(time.RFC3339)),
		fmt.Sprintf(`{"start":%q,"end":%q}`, trimEnd.Format(time.RFC3339), trimStart.Format(time.RFC3339)),
	}
	for _, body := range badBounds {
		rec := patchActivity(t, s, appClient, id, body)
		if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "invalid_range" {
			t.Fatalf("bad patch %s = %d %s, want 400 invalid_range", body, rec.Code, rec.Body.String())
		}
		_ = errorMessage(t, rec)
		if got := activityList(t, s, dashboardClient, dayKey); !reflect.DeepEqual(got, trimmedList) {
			t.Fatalf("rejected patch changed activities: %+v", got)
		}
	}

	webWrites := []struct {
		name string
		rec  *httptest.ResponseRecorder
	}{
		{"patch", patchActivity(t, s, dashboardClient, id, trimBody)},
		{"delete", deleteActivity(t, s, dashboardClient, id)},
		{"restore", restoreActivity(t, s, dashboardClient, id)},
		{"keep", keepActivity(t, s, dashboardClient, id)},
		{"create", postActivity(t, s, dashboardClient, map[string]any{
			"dayKey": dayKey, "start": started.Format(time.RFC3339),
			"end": started.Add(time.Hour).Format(time.RFC3339), "sportId": "run",
		})},
		{"dismiss", dismissSuggestion(t, s, dashboardClient, id)},
	}
	for _, write := range webWrites {
		if write.rec.Code != http.StatusForbidden || errorCode(t, write.rec) != "forbidden" {
			t.Fatalf("web %s = %d %s, want 403 forbidden", write.name, write.rec.Code, write.rec.Body.String())
		}
	}

	for _, unknown := range []struct {
		name string
		rec  *httptest.ResponseRecorder
	}{
		{"patch", patchActivity(t, s, appClient, "u0", trimBody)},
		{"delete", deleteActivity(t, s, appClient, "u0")},
		{"restore", restoreActivity(t, s, appClient, "u0")},
		{"keep", keepActivity(t, s, appClient, "u0")},
		{"dismiss", dismissSuggestion(t, s, appClient, "not-an-activity")},
	} {
		if unknown.rec.Code != http.StatusNotFound || errorCode(t, unknown.rec) != "not_found" {
			t.Fatalf("unknown %s = %d %s, want 404 not_found",
				unknown.name, unknown.rec.Code, unknown.rec.Body.String())
		}
	}

	rebuilt := replayIntoFreshDB(t, s)
	if got := activityList(t, rebuilt, dashboardClient, dayKey); !reflect.DeepEqual(got, trimmedList) {
		t.Fatalf("rebuilt activities = %+v, want %+v", got, trimmedList)
	}
	if got := dailyCalories(t, rebuilt, dayKey, dayKey)[dayKey]; got == nil || *got != *trimmedKcal {
		t.Fatalf("rebuilt dayCaloriesKcal = %v, want %d", got, *trimmedKcal)
	}

	rec = deleteActivity(t, s, appClient, id)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE status %d: %s", rec.Code, rec.Body.String())
	}
	firstDeletedAt := s.queryText(t, `SELECT deleted_at::text FROM activity_edits WHERE activity_id = $1`, id)
	if again := deleteActivity(t, s, appClient, id); again.Code != http.StatusNoContent {
		t.Fatalf("repeated DELETE status %d: %s", again.Code, again.Body.String())
	}
	if got := s.queryText(t, `SELECT deleted_at::text FROM activity_edits WHERE activity_id = $1`, id); got != firstDeletedAt {
		t.Fatalf("repeated delete changed deleted_at from %s to %s", firstDeletedAt, got)
	}
	if rows := activityList(t, s, dashboardClient, dayKey); len(rows) != 0 {
		t.Fatalf("activities after delete = %+v, want none", rows)
	}
	deletedKcal := dailyCalories(t, s, dayKey, dayKey)[dayKey]
	if deletedKcal != nil && trimmedKcal != nil && *deletedKcal == *trimmedKcal {
		t.Fatalf("delete left dayCaloriesKcal unchanged at %d", *deletedKcal)
	}
	deletedRebuilt := replayIntoFreshDB(t, s)
	if rows := activityList(t, deletedRebuilt, dashboardClient, dayKey); len(rows) != 0 {
		t.Fatalf("rebuilt deleted activities = %+v, want none", rows)
	}

	if rec := restoreActivity(t, s, appClient, id); rec.Code != http.StatusNoContent {
		t.Fatalf("restore status %d: %s", rec.Code, rec.Body.String())
	}
	if again := restoreActivity(t, s, appClient, id); again.Code != http.StatusNoContent {
		t.Fatalf("repeated restore status %d: %s", again.Code, again.Body.String())
	}
	if got := activityList(t, s, dashboardClient, dayKey); !reflect.DeepEqual(got, trimmedList) {
		t.Fatalf("restored activities = %+v, want %+v", got, trimmedList)
	}
	if got := dailyCalories(t, s, dayKey, dayKey)[dayKey]; got == nil || *got != *trimmedKcal {
		t.Fatalf("restored dayCaloriesKcal = %v, want %d", got, *trimmedKcal)
	}

	originalBody := fmt.Sprintf(`{"start":%q,"end":%q}`,
		started.Format(time.RFC3339), started.Add(30*time.Minute).Format(time.RFC3339))
	if rec := patchActivity(t, s, appClient, id, originalBody); rec.Code != http.StatusNoContent {
		t.Fatalf("clear PATCH status %d: %s", rec.Code, rec.Body.String())
	}
	if n := s.count(t, "activity_edits"); n != 0 {
		t.Fatalf("activity_edits after clearing = %d, want 0", n)
	}
	if got := activityList(t, s, dashboardClient, dayKey); !reflect.DeepEqual(got, beforeList) {
		t.Fatalf("cleared activities = %+v, want %+v", got, beforeList)
	}
	if got := dailyCalories(t, s, dayKey, dayKey)[dayKey]; got == nil || *got != *beforeKcal {
		t.Fatalf("cleared dayCaloriesKcal = %v, want %d", got, *beforeKcal)
	}
}

func TestActivityKeepAutoChangesListCaloriesAndRebuild(t *testing.T) {
	s := newStack(t)
	putEnergyProfile(t, s)
	day := health.Day(2026, 12, 6)
	dayKey := "2026-12-06"
	start := day.Add(10 * time.Hour)
	minuteUpload(t, s, "auto-detected", start, 12, 60, 60)

	beforeList := activityList(t, s, dashboardClient, dayKey)
	if len(beforeList) != 1 || beforeList[0].Kind != "auto" || !strings.HasPrefix(beforeList[0].ID, "u") {
		t.Fatalf("auto activities = %+v", beforeList)
	}
	id := beforeList[0].ID
	beforeKcal := dailyCalories(t, s, dayKey, dayKey)[dayKey]
	if beforeKcal == nil || *beforeKcal <= 0 {
		t.Fatalf("auto baseline dayCaloriesKcal = %v, want positive", beforeKcal)
	}

	if rec := keepActivity(t, s, appClient, id); rec.Code != http.StatusNoContent {
		t.Fatalf("keep status %d: %s", rec.Code, rec.Body.String())
	}
	if again := keepActivity(t, s, appClient, id); again.Code != http.StatusNoContent {
		t.Fatalf("repeated keep status %d: %s", again.Code, again.Body.String())
	}
	keptList := activityList(t, s, dashboardClient, dayKey)
	keptRow, ok := activityByID(t, keptList, id)
	if !ok || keptRow.Kind != "workout" || keptRow.StartedAt != beforeList[0].StartedAt ||
		keptRow.EndedAt != beforeList[0].EndedAt || keptRow.DurationSec != beforeList[0].DurationSec {
		t.Fatalf("kept activities = %+v, want kind workout with same bounds", keptList)
	}
	keptKcal := dailyCalories(t, s, dayKey, dayKey)[dayKey]
	if keptKcal == nil || *keptKcal == *beforeKcal {
		t.Fatalf("kept dayCaloriesKcal = %v, want changed from %d", keptKcal, *beforeKcal)
	}

	rebuilt := replayIntoFreshDB(t, s)
	if got := activityList(t, rebuilt, dashboardClient, dayKey); !reflect.DeepEqual(got, keptList) {
		t.Fatalf("rebuilt activities = %+v, want %+v", got, keptList)
	}
	if got := dailyCalories(t, rebuilt, dayKey, dayKey)[dayKey]; got == nil || *got != *keptKcal {
		t.Fatalf("rebuilt dayCaloriesKcal = %v, want %d", got, *keptKcal)
	}

	manual := postActivity(t, s, appClient, map[string]any{
		"dayKey": dayKey, "start": start.Add(2 * time.Hour).Format(time.RFC3339),
		"end": start.Add(3 * time.Hour).Format(time.RFC3339), "sportId": "run",
	})
	if manual.Code != http.StatusOK {
		t.Fatalf("manual create status %d: %s", manual.Code, manual.Body.String())
	}
	var manualRow activityRowJSON
	if err := json.Unmarshal(manual.Body.Bytes(), &manualRow); err != nil {
		t.Fatalf("decode manual row: %v", err)
	}
	rec := keepActivity(t, s, appClient, manualRow.ID)
	if rec.Code != http.StatusConflict && rec.Code != http.StatusBadRequest {
		t.Fatalf("keep non-auto = %d %s, want 409 or 400", rec.Code, rec.Body.String())
	}
	if rec.Code == http.StatusConflict && errorCode(t, rec) != "activity_not_auto" {
		t.Fatalf("keep non-auto code = %q", errorCode(t, rec))
	}
	_ = errorMessage(t, rec)
}

func TestManualWorkoutCreateListOverlayAndRebuild(t *testing.T) {
	s := newStack(t)
	putEnergyProfile(t, s)
	dayKey := "2026-12-06"
	day := health.Day(2026, 12, 6)
	start := day.Add(10 * time.Hour)
	end := start.Add(30 * time.Minute)

	rec := postActivity(t, s, appClient, map[string]any{
		"dayKey": dayKey, "start": start.Format(time.RFC3339),
		"end": end.Format(time.RFC3339), "sportId": "run",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/activities status %d: %s", rec.Code, rec.Body.String())
	}
	var created activityRowJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created activity: %v", err)
	}
	idPattern := regexp.MustCompile(`^man_[0-9a-f]{16}$`)
	if !idPattern.MatchString(created.ID) || created.Kind != "workout" || created.DayKey != dayKey ||
		created.StartedAt != formatUTC(start) || created.EndedAt != formatUTC(end) ||
		created.DurationSec != 1800 || created.SportType != 0 || created.SportName != "" ||
		created.SportID == nil || *created.SportID != "run" ||
		created.Calories != nil || created.AvgHr != nil || created.MaxHr != nil ||
		created.MinHr != nil || created.Steps != nil || created.HasDetail {
		t.Fatalf("created manual activity = %+v", created)
	}
	if beforeList := activityList(t, s, dashboardClient, dayKey); len(beforeList) != 1 ||
		!reflect.DeepEqual(beforeList[0], created) {
		t.Fatalf("listed manual activity = %+v, want %+v", beforeList, created)
	}
	beforeKcal := dailyCalories(t, s, dayKey, dayKey)[dayKey]
	if beforeKcal == nil || *beforeKcal <= 0 {
		t.Fatalf("manual dayCaloriesKcal = %v, want positive", beforeKcal)
	}

	badPosts := []map[string]any{
		{"dayKey": "2026-12-07", "start": start.Format(time.RFC3339), "end": end.Format(time.RFC3339), "sportId": "run"},
		{"dayKey": dayKey, "start": start.Format(time.RFC3339), "end": start.Format(time.RFC3339), "sportId": "run"},
		{"dayKey": dayKey, "start": start.Format(time.RFC3339), "end": start.Format(time.RFC3339), "sportId": ""},
	}
	futureStart := time.Now().UTC().Add(2 * time.Hour)
	futureEnd := futureStart.Add(time.Hour)
	badPosts = append(badPosts, map[string]any{
		"dayKey": health.DayOf(futureStart).Format(health.DateLayout),
		"start":  futureStart.Format(time.RFC3339), "end": futureEnd.Format(time.RFC3339), "sportId": "run",
	})
	for _, fields := range badPosts {
		rec := postActivity(t, s, appClient, fields)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("bad manual post %+v = %d %s, want 400", fields, rec.Code, rec.Body.String())
		}
		_ = errorMessage(t, rec)
	}
	if n := s.count(t, "manual_workouts"); n != 1 {
		t.Fatalf("manual_workouts after rejected posts = %d, want 1", n)
	}

	trimStart := start.Add(5 * time.Minute)
	trimEnd := end.Add(-5 * time.Minute)
	trimBody := fmt.Sprintf(`{"start":%q,"end":%q}`,
		trimStart.Format(time.RFC3339), trimEnd.Format(time.RFC3339))
	if rec := patchActivity(t, s, appClient, created.ID, trimBody); rec.Code != http.StatusNoContent {
		t.Fatalf("manual PATCH status %d: %s", rec.Code, rec.Body.String())
	}
	trimmedList := activityList(t, s, dashboardClient, dayKey)
	if len(trimmedList) != 1 || trimmedList[0].ID != created.ID ||
		trimmedList[0].StartedAt != formatUTC(trimStart) || trimmedList[0].EndedAt != formatUTC(trimEnd) ||
		trimmedList[0].DurationSec != 1200 || trimmedList[0].SportID == nil || *trimmedList[0].SportID != "run" {
		t.Fatalf("trimmed manual activity = %+v", trimmedList)
	}
	trimmedKcal := dailyCalories(t, s, dayKey, dayKey)[dayKey]
	if trimmedKcal == nil || *trimmedKcal == *beforeKcal {
		t.Fatalf("manual trimmed dayCaloriesKcal = %v, want changed from %d", trimmedKcal, *beforeKcal)
	}
	if rec := patchActivity(t, s, appClient, created.ID,
		fmt.Sprintf(`{"start":%q,"end":%q}`, start.Add(-time.Minute).Format(time.RFC3339), end.Format(time.RFC3339))); rec.Code != http.StatusBadRequest {
		t.Fatalf("manual out of bounds = %d %s, want 400", rec.Code, rec.Body.String())
	}

	rebuilt := replayIntoFreshDB(t, s)
	if got := activityList(t, rebuilt, dashboardClient, dayKey); !reflect.DeepEqual(got, trimmedList) {
		t.Fatalf("rebuilt manual activities = %+v, want %+v", got, trimmedList)
	}
	if got := dailyCalories(t, rebuilt, dayKey, dayKey)[dayKey]; got == nil || *got != *trimmedKcal {
		t.Fatalf("rebuilt manual dayCaloriesKcal = %v, want %d", got, *trimmedKcal)
	}
	if rebuilt.count(t, "manual_workouts") != 1 || rebuilt.count(t, "activity_edits") != 1 {
		t.Fatalf("rebuilt rows: manual=%d edits=%d", rebuilt.count(t, "manual_workouts"), rebuilt.count(t, "activity_edits"))
	}

	if rec := deleteActivity(t, s, appClient, created.ID); rec.Code != http.StatusNoContent {
		t.Fatalf("manual DELETE status %d: %s", rec.Code, rec.Body.String())
	}
	if rows := activityList(t, s, dashboardClient, dayKey); len(rows) != 0 {
		t.Fatalf("manual activities after delete = %+v", rows)
	}
	if got := dailyCalories(t, s, dayKey, dayKey)[dayKey]; got != nil {
		t.Fatalf("manual dayCaloriesKcal after delete = %v, want null", *got)
	}
	if rec := restoreActivity(t, s, appClient, created.ID); rec.Code != http.StatusNoContent {
		t.Fatalf("manual restore status %d: %s", rec.Code, rec.Body.String())
	}
	if got := activityList(t, s, dashboardClient, dayKey); !reflect.DeepEqual(got, trimmedList) {
		t.Fatalf("restored manual activities = %+v, want %+v", got, trimmedList)
	}
}

func TestWorkoutSuggestionsRulesAndDismiss(t *testing.T) {
	s := newStack(t)
	today := health.DayOf(time.Now())
	seedSyncSession(t, s, "suggest-session")
	at := func(day time.Time, hour int) time.Time {
		return day.Add(time.Duration(hour) * time.Hour)
	}
	type autoRow struct {
		name  string
		start time.Time
	}
	rows := []autoRow{
		{"oldest", at(today.AddDate(0, 0, -6), 9)},
		{"deleted", at(today.AddDate(0, 0, -3), 9)},
		{"dismissed", at(today.AddDate(0, 0, -2), 9)},
		{"kept", at(today.AddDate(0, 0, -1), 9)},
		{"normal", at(today, 8)},
		{"newest", at(today, 12)},
		{"too-old", at(today.AddDate(0, 0, -7), 9)},
	}
	var values []string
	ids := make(map[string]string, len(rows))
	for _, row := range rows {
		start, end := row.start, row.start.Add(30*time.Minute)
		id := fmt.Sprintf("u%d", start.Unix())
		ids[row.name] = id
		values = append(values, fmt.Sprintf(
			`('%s','auto','%s',0,'Walk',false,'%s','suggest-session')`,
			start.UTC().Format(time.RFC3339), end.UTC().Format(time.RFC3339),
			start.UTC().Format(time.RFC3339)))
	}
	workoutStart := at(today, 13)
	values = append(values, fmt.Sprintf(
		`('%s','workout','%s',1,'Run',false,'%s','suggest-session')`,
		workoutStart.UTC().Format(time.RFC3339), workoutStart.Add(30*time.Minute).UTC().Format(time.RFC3339),
		workoutStart.UTC().Format(time.RFC3339)))
	execute(t, s, `INSERT INTO activities
		(started_at, kind, ended_at, sport_type, sport_name, has_detail, observed_at, session_id)
		VALUES `+strings.Join(values, ","))

	if rec := deleteActivity(t, s, appClient, ids["deleted"]); rec.Code != http.StatusNoContent {
		t.Fatalf("delete suggestion row status %d: %s", rec.Code, rec.Body.String())
	}
	if rec := keepActivity(t, s, appClient, ids["kept"]); rec.Code != http.StatusNoContent {
		t.Fatalf("keep suggestion row status %d: %s", rec.Code, rec.Body.String())
	}
	if rec := dismissSuggestion(t, s, appClient, ids["dismissed"]); rec.Code != http.StatusNoContent {
		t.Fatalf("dismiss status %d: %s", rec.Code, rec.Body.String())
	}
	firstDismissedAt := s.queryText(t, `SELECT dismissed_at::text FROM activity_edits WHERE activity_id = $1`, ids["dismissed"])
	if rec := dismissSuggestion(t, s, appClient, ids["dismissed"]); rec.Code != http.StatusNoContent {
		t.Fatalf("repeated dismiss status %d: %s", rec.Code, rec.Body.String())
	}
	if got := s.queryText(t, `SELECT dismissed_at::text FROM activity_edits WHERE activity_id = $1`, ids["dismissed"]); got != firstDismissedAt {
		t.Fatalf("repeated dismiss changed dismissed_at from %s to %s", firstDismissedAt, got)
	}

	for _, client := range []auth.Client{dashboardClient, appClient} {
		got := suggestionsList(t, s, client)
		wantIDs := []string{ids["newest"], ids["normal"], ids["oldest"]}
		if len(got) != len(wantIDs) {
			t.Fatalf("suggestions = %+v, want %v", got, wantIDs)
		}
		for i, suggestion := range got {
			if suggestion.ID != wantIDs[i] {
				t.Fatalf("suggestion[%d] = %+v, want id %s", i, suggestion, wantIDs[i])
			}
			if suggestion.SportID != nil {
				t.Fatalf("suggestion sportId = %v, want null", *suggestion.SportID)
			}
		}
		if got[0].Start != formatUTC(at(today, 12)) ||
			got[0].End != formatUTC(at(today, 12).Add(30*time.Minute)) {
			t.Fatalf("newest suggestion = %+v", got[0])
		}
	}

	newestID := ids["newest"]
	if rec := dismissSuggestion(t, s, appClient, newestID); rec.Code != http.StatusNoContent {
		t.Fatalf("dismiss newest status %d: %s", rec.Code, rec.Body.String())
	}
	after := suggestionsList(t, s, dashboardClient)
	if len(after) != 2 || after[0].ID != ids["normal"] || after[1].ID != ids["oldest"] {
		t.Fatalf("suggestions after dismiss = %+v", after)
	}
	if rec := dismissSuggestion(t, s, appClient, "unknown-id"); rec.Code != http.StatusNotFound {
		t.Fatalf("dismiss unknown = %d %s, want 404", rec.Code, rec.Body.String())
	}
	if rec := dismissSuggestion(t, s, dashboardClient, ids["normal"]); rec.Code != http.StatusForbidden {
		t.Fatalf("web dismiss = %d %s, want 403", rec.Code, rec.Body.String())
	}
}

// A phone workout is stored with fractions of a second and served without them.
func TestActivityTrimAcceptsTheServedBounds(t *testing.T) {
	s := newStack(t)
	started := time.Date(2026, 12, 6, 10, 0, 36, 363_000_000, time.UTC)
	ended := started.Add(30*time.Minute + 70*time.Millisecond)
	const clientID = "w_fraction"
	id := workoutReply(t, s, workoutBody(t, map[string]any{
		"clientId": clientID, "sportId": "badminton", "state": "finished",
		"startedAt": started.Format(time.RFC3339Nano), "endedAt": ended.Format(time.RFC3339Nano),
		"pauses": []any{}, "samples": []any{},
	}), clientID)["id"].(string)
	servedStart, servedEnd := started.Truncate(time.Second), ended.Truncate(time.Second)
	laterStart, earlierEnd := servedStart.Add(2*time.Minute), servedEnd.Add(-2*time.Minute)

	for _, tc := range []struct {
		name       string
		start, end time.Time
		refused    bool
		wantStart  time.Time
		wantEnd    time.Time
		edits      int
	}{
		{name: "only the end", start: servedStart, end: earlierEnd, wantStart: started, wantEnd: earlierEnd, edits: 1},
		{name: "only the start", start: laterStart, end: servedEnd, wantStart: laterStart, wantEnd: ended, edits: 1},
		{name: "both", start: laterStart, end: earlierEnd, wantStart: laterStart, wantEnd: earlierEnd, edits: 1},
		{name: "start before the original", start: servedStart.Add(-time.Second), end: earlierEnd, refused: true},
		{name: "end after the original", start: laterStart, end: servedEnd.Add(time.Second), refused: true},
		{name: "the served bounds clear the trim", start: servedStart, end: servedEnd},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before, _ := decodeActivityDetail(t, s, id)
			rec := patchActivity(t, s, appClient, id,
				fmt.Sprintf(`{"start":%q,"end":%q}`, formatUTC(tc.start), formatUTC(tc.end)))
			detail, _ := decodeActivityDetail(t, s, id)
			if tc.refused {
				if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "invalid_range" {
					t.Fatalf("PATCH = %d %s, want 400 invalid_range", rec.Code, rec.Body.String())
				}
				if detail.StartedAt != before.StartedAt || detail.EndedAt != before.EndedAt {
					t.Fatalf("a refused trim changed the workout: %s to %s", detail.StartedAt, detail.EndedAt)
				}
				return
			}
			if rec.Code != http.StatusNoContent {
				t.Fatalf("PATCH = %d %s, want 204", rec.Code, rec.Body.String())
			}
			if detail.StartedAt != formatUTC(tc.start) || detail.EndedAt != formatUTC(tc.end) {
				t.Fatalf("served %s to %s, want %s to %s", detail.StartedAt, detail.EndedAt, formatUTC(tc.start), formatUTC(tc.end))
			}
			if n := s.count(t, "activity_edits"); n != tc.edits {
				t.Fatalf("activity_edits rows = %d, want %d", n, tc.edits)
			}
			if tc.edits == 0 {
				return
			}
			if n := s.countWhere(t, "activity_edits", fmt.Sprintf("edited_start = '%s' AND edited_end = '%s'",
				tc.wantStart.Format(time.RFC3339Nano), tc.wantEnd.Format(time.RFC3339Nano))); n != 1 {
				t.Fatal("the stored bounds are not the originals where the served ones were sent back")
			}
		})
	}
}
