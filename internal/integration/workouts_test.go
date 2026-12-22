package integration

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/auth"
	"github.com/Anshuman115/heliolytics/internal/health"
)

func workoutBody(t *testing.T, fields map[string]any) []byte {
	t.Helper()
	raw, err := json.Marshal(fields)
	if err != nil {
		t.Fatalf("marshal workout body: %v", err)
	}
	return raw
}

func workoutReply(t *testing.T, s *stack, body []byte, clientID string) map[string]any {
	t.Helper()
	recorder := s.serve(s.newRequest(t, appClient, http.MethodPut, "/api/workouts/"+clientID, "", body, "application/json"))
	if recorder.Code != http.StatusOK {
		t.Fatalf("workout PUT status %d: %s", recorder.Code, recorder.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode workout reply: %v (%s)", err, recorder.Body.String())
	}
	return out
}

func workoutStatus(t *testing.T, s *stack, client auth.Client, method, path string, body []byte) (int, string, string) {
	t.Helper()
	recorder := s.serve(s.newRequest(t, client, method, path, "", body, "application/json"))
	code := ""
	if recorder.Code >= http.StatusBadRequest {
		code = errorCode(t, recorder)
	}
	return recorder.Code, code, recorder.Body.String()
}

func TestPhoneWorkoutUploadLifecycleAndActivityListing(t *testing.T) {
	s := newStack(t)
	const clientID = "w_1786355400000"
	started := "2026-12-06T04:30:00Z"
	ended := "2026-12-06T05:00:00Z"
	startBody := workoutBody(t, map[string]any{
		"clientId": clientID, "sportId": "run", "sportFamily": "distance",
		"state": "recording", "startedAt": started,
		"plan":   map[string]any{"sets": 3, "reps": 10, "restSec": 90, "exercise": "Bench press"},
		"events": []any{}, "peakHrByRound": []any{}, "laps": []any{}, "pauses": []any{},
		"samples": []any{
			map[string]any{"ts": "2026-12-06T04:30:05Z", "lat": 12.9716, "lng": 77.5946, "accM": 6},
			map[string]any{"ts": "2026-12-06T04:30:06Z", "hr": 140},
		},
	})
	startReply := workoutReply(t, s, startBody, clientID)
	id, _ := startReply["id"].(string)
	if id == "" || startReply["state"] != "recording" {
		t.Fatalf("start reply = %+v", startReply)
	}
	if gps, _ := startReply["gps"].([]any); len(gps) != 1 {
		t.Fatalf("start gps = %v", startReply["gps"])
	}
	if hrSamples, _ := startReply["hrSamples"].([]any); len(hrSamples) != 1 || hrSamples[0].(map[string]any)["hr"].(float64) != 140 {
		t.Fatalf("start hrSamples = %v", startReply["hrSamples"])
	}
	if s.count(t, "phone_workouts") != 1 || s.count(t, "phone_workout_samples") != 2 {
		t.Fatalf("after start rows: workouts=%d samples=%d", s.count(t, "phone_workouts"), s.count(t, "phone_workout_samples"))
	}

	progressBody := workoutBody(t, map[string]any{
		"clientId": clientID, "sportId": "run", "sportFamily": "distance",
		"state": "paused", "startedAt": started, "distanceM": 900,
		"samples": []any{map[string]any{"ts": "2026-12-06T04:35:00Z", "lat": 12.972, "lng": 77.595}},
	})
	progressReply := workoutReply(t, s, progressBody, clientID)
	if progressReply["id"] != id || progressReply["state"] != "paused" {
		t.Fatalf("progress reply = %+v", progressReply)
	}
	if s.count(t, "phone_workouts") != 1 || s.queryText(t, `SELECT count(*)::text FROM phone_workout_samples WHERE client_id = $1`, clientID) != "1" {
		t.Fatal("progress did not replace samples or kept one row")
	}
	if rec := s.get(t, dashboardClient, "/api/activities", "from=2026-12-06&to=2026-12-06"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"activities":[]`) {
		t.Fatalf("unfinished activity listing = %d %s", rec.Code, rec.Body.String())
	}

	finishBody := workoutBody(t, map[string]any{
		"clientId": clientID, "sportId": "run", "sportFamily": "distance",
		"state": "finished", "startedAt": started, "endedAt": ended,
		"distanceM": 5000, "paceSecPerKm": 360, "elapsedSec": 1800, "steps": 400, "effort": 7,
		"plan": map[string]any{"sets": 2, "reps": 8, "restSec": 60, "exercise": "Squat"},
		"events": []any{
			map[string]any{"type": "set", "n": 1, "reps": 10, "kg": 40, "durationSec": 48, "at": "2026-12-06T04:40:00Z"},
			map[string]any{"type": "set", "n": 2, "reps": 8, "kg": 45, "durationSec": 44, "at": "2026-12-06T04:50:00Z"},
			map[string]any{"type": "round", "n": 1, "at": "2026-12-06T04:55:00Z"},
		},
		"peakHrByRound": []any{map[string]any{"round": 1, "bpm": 162}},
		"laps":          []any{map[string]any{"n": 1, "at": "2026-12-06T04:40:00Z", "distanceM": 1000}},
		"pauses":        []any{map[string]any{"startedAt": "2026-12-06T04:45:00Z", "endedAt": "2026-12-06T04:46:00Z"}},
		"samples": []any{
			map[string]any{"ts": "2026-12-06T05:00:10Z", "lat": 13.0, "lng": 77.6, "accM": 5, "hr": 150, "distanceM": 5000},
			map[string]any{"ts": "2026-12-06T05:00:11Z", "hr": 151},
		},
	})
	finishReply := workoutReply(t, s, finishBody, clientID)
	if finishReply["id"] != id || finishReply["state"] != "finished" || finishReply["distanceM"].(float64) != 5000 {
		t.Fatalf("finish reply = %+v", finishReply)
	}
	if plan, _ := finishReply["plan"].(map[string]any); plan == nil || plan["sets"].(float64) != 2 {
		t.Fatalf("finish plan = %v", finishReply["plan"])
	}
	if events, _ := finishReply["events"].([]any); len(events) != 3 {
		t.Fatalf("finish events = %v", finishReply["events"])
	}
	if gps, _ := finishReply["gps"].([]any); len(gps) != 1 {
		t.Fatalf("finish gps = %v", finishReply["gps"])
	}
	if hrSamples, _ := finishReply["hrSamples"].([]any); len(hrSamples) != 1 {
		t.Fatalf("finish hrSamples = %v", finishReply["hrSamples"])
	}
	if s.count(t, "phone_workouts") != 1 || s.queryText(t, `SELECT id FROM phone_workouts WHERE client_id = $1`, clientID) != id {
		t.Fatal("finish changed workout row or id")
	}
	updatedAt := s.queryText(t, `SELECT updated_at::text FROM phone_workouts WHERE client_id = $1`, clientID)

	rec := s.get(t, dashboardClient, "/api/activities", "from=2026-12-06&to=2026-12-06")
	if rec.Code != http.StatusOK {
		t.Fatalf("activities status %d: %s", rec.Code, rec.Body.String())
	}
	var activities struct {
		Activities []struct {
			ID          string   `json:"id"`
			Kind        string   `json:"kind"`
			DayKey      string   `json:"dayKey"`
			DurationSec int      `json:"durationSec"`
			SportID     *string  `json:"sportId"`
			DistanceM   *float64 `json:"distanceM"`
			Sets        *int     `json:"sets"`
			Steps       *int     `json:"steps"`
		} `json:"activities"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &activities); err != nil {
		t.Fatalf("decode activities: %v", err)
	}
	if len(activities.Activities) != 1 {
		t.Fatalf("activities = %+v", activities.Activities)
	}
	row := activities.Activities[0]
	if row.ID != id || row.Kind != "workout" || row.DayKey != "2026-12-06" || row.DurationSec != 1800 ||
		row.SportID == nil || *row.SportID != "run" || row.DistanceM == nil || *row.DistanceM != 5000 ||
		row.Sets == nil || *row.Sets != 2 || row.Steps == nil || *row.Steps != 400 {
		t.Fatalf("activity row = %+v", row)
	}

	staleBody := workoutBody(t, map[string]any{
		"clientId": clientID, "sportId": "run", "sportFamily": "distance",
		"state": "recording", "startedAt": started, "distanceM": 999,
		"samples": []any{map[string]any{"ts": "2026-12-06T04:31:00Z", "hr": 130}},
	})
	staleReply := workoutReply(t, s, staleBody, clientID)
	if !reflect.DeepEqual(staleReply, finishReply) {
		t.Fatalf("stale progress reply = %+v, want finished replay %+v", staleReply, finishReply)
	}
	if got := s.queryText(t, `SELECT distance_m::text || '|' || updated_at::text FROM phone_workouts WHERE client_id = $1`, clientID); got != "5000|"+updatedAt {
		t.Fatalf("stale progress changed row: %s", got)
	}

	retryReply := workoutReply(t, s, finishBody, clientID)
	if !reflect.DeepEqual(retryReply, finishReply) {
		t.Fatalf("idempotent retry reply = %+v, want %+v", retryReply, finishReply)
	}
	if got := s.queryText(t, `SELECT updated_at::text FROM phone_workouts WHERE client_id = $1`, clientID); got != updatedAt {
		t.Fatalf("idempotent retry updated row: %s != %s", got, updatedAt)
	}
	if s.count(t, "phone_workouts") != 1 || s.queryText(t, `SELECT count(*)::text FROM phone_workout_samples WHERE client_id = $1`, clientID) != "2" {
		t.Fatal("idempotent retry changed rows")
	}
}

func TestPhoneWorkoutUploadRejectsInvalidBodyAndWebKey(t *testing.T) {
	s := newStack(t)
	const clientID = "w_reject"
	started := "2026-12-06T04:30:00Z"
	base := map[string]any{
		"clientId": clientID, "sportId": "run", "sportFamily": "distance",
		"state": "recording", "startedAt": started,
		"samples": []any{map[string]any{"ts": "2026-12-06T04:30:05Z", "lat": 12.9716, "lng": 77.5946}},
	}
	startReply := workoutReply(t, s, workoutBody(t, base), clientID)
	id := startReply["id"].(string)
	stateBefore := s.queryText(t, `SELECT state || '|' || coalesce(distance_m::text, 'null') || '|' || updated_at::text FROM phone_workouts WHERE client_id = $1`, clientID)

	mismatch := make(map[string]any)
	for k, v := range base {
		mismatch[k] = v
	}
	mismatch["clientId"] = "other"
	invalidBodies := []struct {
		name string
		body []byte
	}{
		{"mismatched client id", workoutBody(t, mismatch)},
		{"finish equal times", workoutBody(t, map[string]any{"clientId": clientID, "sportId": "run", "state": "finished", "startedAt": started, "endedAt": started})},
		{"finish earlier", workoutBody(t, map[string]any{"clientId": clientID, "sportId": "run", "state": "finished", "startedAt": started, "endedAt": "2026-12-06T04:29:59Z"})},
		{"finish without end", workoutBody(t, map[string]any{"clientId": clientID, "sportId": "run", "state": "finished", "startedAt": started})},
		{"unknown state", workoutBody(t, map[string]any{"clientId": clientID, "sportId": "run", "state": "stopped", "startedAt": started})},
		{"unknown family", workoutBody(t, map[string]any{"clientId": clientID, "sportId": "run", "sportFamily": "ski", "state": "recording", "startedAt": started})},
		{"unknown top-level field", workoutBody(t, map[string]any{"clientId": clientID, "sportId": "run", "state": "recording", "startedAt": started, "id": "act_x"})},
		{"gps missing lng", workoutBody(t, map[string]any{"clientId": clientID, "sportId": "run", "state": "recording", "startedAt": started, "samples": []any{map[string]any{"ts": started, "lat": 12.9}}})},
		{"empty sample", workoutBody(t, map[string]any{"clientId": clientID, "sportId": "run", "state": "recording", "startedAt": started, "samples": []any{map[string]any{"ts": started}}})},
		{"malformed json", []byte(`{"clientId":`)},
		{"empty body", nil},
	}
	for _, tc := range invalidBodies {
		t.Run(tc.name, func(t *testing.T) {
			status, code, body := workoutStatus(t, s, appClient, http.MethodPut, "/api/workouts/"+clientID, tc.body)
			if status != http.StatusBadRequest || code != "invalid_body" {
				t.Fatalf("status=%d code=%q body=%s", status, code, body)
			}
		})
	}
	if got := s.queryText(t, `SELECT state || '|' || coalesce(distance_m::text, 'null') || '|' || updated_at::text FROM phone_workouts WHERE client_id = $1`, clientID); got != stateBefore {
		t.Fatalf("invalid writes changed snapshot: %s != %s", got, stateBefore)
	}
	if got := s.queryText(t, `SELECT id FROM phone_workouts WHERE client_id = $1`, clientID); got != id || s.count(t, "phone_workouts") != 1 {
		t.Fatal("invalid writes changed row identity")
	}

	finish := workoutBody(t, map[string]any{"clientId": clientID, "sportId": "run", "state": "finished", "startedAt": started, "endedAt": "2026-12-06T05:00:00Z"})
	status, code, _ := workoutStatus(t, s, dashboardClient, http.MethodPut, "/api/workouts/"+clientID, finish)
	if status != http.StatusForbidden || code != "forbidden" {
		t.Fatalf("web PUT status=%d code=%q", status, code)
	}
	if got := s.queryText(t, `SELECT state || '|' || coalesce(distance_m::text, 'null') || '|' || updated_at::text FROM phone_workouts WHERE client_id = $1`, clientID); got != stateBefore {
		t.Fatalf("web write changed snapshot: %s", got)
	}

	for _, method := range []string{http.MethodGet, http.MethodPost} {
		status, code, _ := workoutStatus(t, s, appClient, method, "/api/workouts/"+clientID, nil)
		if status != http.StatusMethodNotAllowed || code != "method_not_allowed" {
			t.Fatalf("%s status=%d code=%q", method, status, code)
		}
	}
	status, code, _ = workoutStatus(t, s, appClient, http.MethodPut, "/api/workouts/", startBodyFor(clientID, started))
	if status != http.StatusNotFound || code != "not_found" {
		t.Fatalf("empty client id status=%d code=%q", status, code)
	}
}

func startBodyFor(clientID, started string) []byte {
	return []byte(fmt.Sprintf(`{"clientId":%q,"sportId":"run","state":"recording","startedAt":%q}`, clientID, started))
}

func seedWorkoutProfileAndRest(t *testing.T, s *stack, day time.Time) {
	t.Helper()
	rec := s.serve(s.newRequest(t, appClient, http.MethodPut, "/api/profile", "",
		[]byte(`{"birthDate":"1996-01-01","sex":"male","heightCm":175,"weightKg":70}`), "application/json"))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("PUT profile status %d: %s", rec.Code, rec.Body.String())
	}
	restAt := day.AddDate(0, 0, -1).Add(8 * time.Hour)
	catalog := []byte(`{"chunked":[{"code":"0x3A","status":"ok","cursor":"2026-12-01T00:00:00Z"}]}`)
	s.uploadOK(t, sessionPart(t, "rest-hr", restAt, restAt.Add(time.Minute)), catalog,
		map[string][]byte{"0x3A": dailyHRBytes(restAt, 22, 60)})
}

func workoutHRSamples(start time.Time, minutes, bpm int) []any {
	out := make([]any, 0, minutes)
	for i := range minutes {
		out = append(out, map[string]any{
			"ts": start.Add(time.Duration(i) * time.Minute).Format(time.RFC3339),
			"hr": bpm,
		})
	}
	return out
}

func TestPhoneWorkoutCaloriesChangeOnFinishAndReplace(t *testing.T) {
	s := newStack(t)
	day := health.Day(2026, 12, 6)
	seedWorkoutProfileAndRest(t, s, day)
	const clientID = "w_calories"
	started := health.Day(2026, 12, 6).Add(10 * time.Hour)
	startText := started.Format(time.RFC3339)
	dayKey := "2026-12-06"

	recording := workoutBody(t, map[string]any{
		"clientId": clientID, "sportId": "run", "state": "recording", "startedAt": startText,
		"samples": workoutHRSamples(started, 30, 150),
	})
	workoutReply(t, s, recording, clientID)
	before := dailyCalories(t, s, dayKey, dayKey)
	if calorie := before[dayKey]; calorie != nil {
		t.Fatalf("unfinished workout calories = %v, want none", *calorie)
	}

	finish := workoutBody(t, map[string]any{
		"clientId": clientID, "sportId": "run", "state": "finished", "startedAt": startText,
		"endedAt": started.Add(30 * time.Minute).Format(time.RFC3339),
		"samples": workoutHRSamples(started, 30, 150),
	})
	workoutReply(t, s, finish, clientID)
	after := dailyCalories(t, s, dayKey, dayKey)
	full := after[dayKey]
	if full == nil || *full <= 0 {
		t.Fatalf("finished workout calories = %v, want positive", full)
	}

	reduced := workoutBody(t, map[string]any{
		"clientId": clientID, "sportId": "run", "state": "finished", "startedAt": startText,
		"endedAt": started.Add(10 * time.Minute).Format(time.RFC3339),
		"samples": workoutHRSamples(started, 10, 150),
	})
	workoutReply(t, s, reduced, clientID)
	short := dailyCalories(t, s, dayKey, dayKey)[dayKey]
	if short == nil || *short <= 0 || *short >= *full {
		t.Fatalf("reduced workout calories = %v, want positive below %d", short, *full)
	}
	if s.count(t, "phone_workouts") != 1 || s.queryText(t, `SELECT count(*)::text FROM phone_workout_samples WHERE client_id = $1`, clientID) != "10" {
		t.Fatal("replacement changed row or sample counts")
	}
}

func TestRebuildKeepsPhoneWorkoutAndCalories(t *testing.T) {
	s := newStack(t)
	day := health.Day(2026, 12, 7)
	seedWorkoutProfileAndRest(t, s, day)
	const clientID = "w_rebuild"
	started := health.Day(2026, 12, 7).Add(9 * time.Hour)
	finish := workoutBody(t, map[string]any{
		"clientId": clientID, "sportId": "cycling", "sportFamily": "distance",
		"state": "finished", "startedAt": started.Format(time.RFC3339),
		"endedAt":   started.Add(15 * time.Minute).Format(time.RFC3339),
		"distanceM": 4200,
		"events":    []any{map[string]any{"type": "set", "n": 1, "at": started.Format(time.RFC3339)}, map[string]any{"type": "set", "n": 2, "at": started.Add(time.Minute).Format(time.RFC3339)}},
		"samples":   workoutHRSamples(started, 15, 150),
	})
	reply := workoutReply(t, s, finish, clientID)
	id := reply["id"].(string)
	const unfinishedID = "w_rebuild_live"
	workoutReply(t, s, workoutBody(t, map[string]any{
		"clientId": unfinishedID, "sportId": "run", "state": "recording", "startedAt": started.Format(time.RFC3339),
	}), unfinishedID)
	dayKey := "2026-12-07"
	sourceCalories := dailyCalories(t, s, dayKey, dayKey)[dayKey]
	if sourceCalories == nil || *sourceCalories <= 0 {
		t.Fatalf("source calories = %v", sourceCalories)
	}
	snapshot := s.queryText(t, `SELECT id || '|' || sport_id || '|' || state || '|' || started_at::text || '|' || ended_at::text || '|' || distance_m::text || '|' || events::text FROM phone_workouts WHERE client_id = $1`, clientID)

	target := replayIntoFreshDB(t, s)
	if target.count(t, "phone_workouts") != 2 {
		t.Fatalf("target phone workouts = %d, want 2", target.count(t, "phone_workouts"))
	}
	if got := target.queryText(t, `SELECT id || '|' || sport_id || '|' || state || '|' || started_at::text || '|' || ended_at::text || '|' || distance_m::text || '|' || events::text FROM phone_workouts WHERE client_id = $1`, clientID); got != snapshot {
		t.Fatalf("target snapshot = %s, want %s", got, snapshot)
	}
	if target.queryText(t, `SELECT count(*)::text FROM phone_workout_samples WHERE client_id = $1`, clientID) != "15" {
		t.Fatal("target samples not copied")
	}
	if got := dailyCalories(t, target, dayKey, dayKey)[dayKey]; got == nil || *got != *sourceCalories {
		t.Fatalf("target calories = %v, want %d", got, *sourceCalories)
	}
	rec := target.get(t, dashboardClient, "/api/activities", "from="+dayKey+"&to="+dayKey)
	if rec.Code != http.StatusOK {
		t.Fatalf("target activities status %d: %s", rec.Code, rec.Body.String())
	}
	var activities struct {
		Activities []struct {
			ID        string   `json:"id"`
			Kind      string   `json:"kind"`
			SportID   *string  `json:"sportId"`
			DistanceM *float64 `json:"distanceM"`
			Sets      *int     `json:"sets"`
		} `json:"activities"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &activities); err != nil {
		t.Fatalf("decode target activities: %v", err)
	}
	if len(activities.Activities) != 1 {
		t.Fatalf("target activities = %+v", activities.Activities)
	}
	row := activities.Activities[0]
	if row.ID != id || row.Kind != "workout" || row.SportID == nil || *row.SportID != "cycling" ||
		row.DistanceM == nil || *row.DistanceM != 4200 || row.Sets == nil || *row.Sets != 2 {
		t.Fatalf("target activity row = %+v", row)
	}
}
