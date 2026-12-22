package integration

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func TestActivityDetailTrimmedBoundsAndWindow(t *testing.T) {
	s := newStack(t)
	putProfileOK(t, s, `{"maxHr":200}`, http.StatusNoContent)
	seedActivityDetailSession(t, s)

	start := time.Date(2026, 12, 6, 18, 0, 0, 0, time.UTC)
	end := start.Add(2 * time.Hour)
	track := start.Unix()
	seedDetailWorkout(t, s, start, end, 92, &track, nil, nil, true)
	seedDetailSamples(t, s, track, start,
		detailSampleSeed{at: start, bpm: 90},
		detailSampleSeed{at: time.Date(2026, 12, 6, 18, 50, 0, 0, time.UTC), bpm: 150},
		detailSampleSeed{at: time.Date(2026, 12, 6, 19, 10, 0, 0, time.UTC), bpm: 120},
		detailSampleSeed{at: end, bpm: 140},
	)
	id := "w" + strconv.FormatInt(start.Unix(), 10)
	trimStart := time.Date(2026, 12, 6, 18, 40, 0, 0, time.UTC)
	trimEnd := time.Date(2026, 12, 6, 19, 20, 0, 0, time.UTC)
	body := fmt.Sprintf(`{"start":%q,"end":%q}`, trimStart.Format(time.RFC3339), trimEnd.Format(time.RFC3339))
	if rec := patchActivity(t, s, appClient, id, body); rec.Code != http.StatusNoContent {
		t.Fatalf("trim status %d: %s", rec.Code, rec.Body.String())
	}

	detail, raw := decodeActivityDetail(t, s, id)
	if detail.ID != id || detail.Kind != "workout" || detail.DayKey != "2026-12-07" ||
		detail.StartedAt != "2026-12-06T18:40:00Z" || detail.EndedAt != "2026-12-06T19:20:00Z" ||
		detail.DurationSec != 2400 || detail.SportType != 92 || detail.SportName != "Badminton" ||
		detail.Source != "recorded" {
		t.Fatalf("trimmed detail = %+v", detail)
	}
	if string(raw["originalStart"]) != `"2026-12-06T18:00:00Z"` || string(raw["originalEnd"]) != `"2026-12-06T20:00:00Z"` {
		t.Fatalf("trimmed original bounds = %s %s", raw["originalStart"], raw["originalEnd"])
	}
	if detail.WeekSessions != 1 {
		t.Fatalf("trimmed weekSessions = %d, want 1", detail.WeekSessions)
	}
	wantZones := []activityDetailZoneBody{
		{Zone: 0, Sec: 0}, {Zone: 1, Sec: 0}, {Zone: 2, Sec: 1},
		{Zone: 3, Sec: 5}, {Zone: 4, Sec: 0}, {Zone: 5, Sec: 0},
	}
	if fmt.Sprint(detail.Zones) != fmt.Sprint(wantZones) {
		t.Fatalf("trimmed zones = %+v, want %+v", detail.Zones, wantZones)
	}
	if string(raw["splits"]) != "null" || string(raw["sets"]) != "null" || string(raw["rounds"]) != "null" {
		t.Fatalf("trimmed collections = splits:%s sets:%s rounds:%s", raw["splits"], raw["sets"], raw["rounds"])
	}
}

func TestActivityDetailDeletedWorkoutIsNotFound(t *testing.T) {
	s := newStack(t)
	seedActivityDetailSession(t, s)
	start := time.Date(2026, 12, 6, 4, 0, 0, 0, time.UTC)
	track := start.Unix()
	seedDetailWorkout(t, s, start, start.Add(time.Hour), 92, &track, nil, nil, false)
	id := "w" + strconv.FormatInt(start.Unix(), 10)
	if rec := deleteActivity(t, s, appClient, id); rec.Code != http.StatusNoContent {
		t.Fatalf("delete status %d: %s", rec.Code, rec.Body.String())
	}
	rec := s.get(t, dashboardClient, "/api/activities/"+id, "")
	if rec.Code != http.StatusNotFound || errorCode(t, rec) != "not_found" {
		t.Fatalf("deleted detail = %d %s", rec.Code, rec.Body.String())
	}
}

func TestActivityDetailKeptAutoWorkout(t *testing.T) {
	s := newStack(t)
	seedActivityDetailSession(t, s)
	start := time.Date(2026, 12, 6, 4, 0, 0, 0, time.UTC)
	end := start.Add(20 * time.Minute)
	if _, err := s.sql.Exec(t.Context(), `INSERT INTO activities
		(started_at, kind, ended_at, sport_type, sport_name, calories, has_detail, observed_at, session_id)
		VALUES ($1, 'auto', $2, 92, 'Stored Auto Name', 120, false, $1, 'detail-session')`,
		start, end); err != nil {
		t.Fatalf("seed auto activity: %v", err)
	}
	id := "u" + strconv.FormatInt(start.Unix(), 10)
	if rec := keepActivity(t, s, appClient, id); rec.Code != http.StatusNoContent {
		t.Fatalf("keep status %d: %s", rec.Code, rec.Body.String())
	}
	body, raw := decodeActivityDetail(t, s, id)
	if body.Kind != "workout" || body.Source != "recorded" || body.SportName != health.SportName(92) ||
		body.DurationSec != 1200 || body.Calories == nil || *body.Calories != 120 ||
		body.CaloriesEstimated || body.HasDetail {
		t.Fatalf("kept auto detail = %+v", body)
	}
	if string(raw["zones"]) != "[]" || body.TrainingLoad != nil || body.LoadUsual != nil ||
		body.CompareToLast != nil || body.RecoveryHours != nil || body.HrDropBpm != nil ||
		body.WeekSessions != 1 {
		t.Fatalf("kept auto derived = zones:%s %+v", raw["zones"], body)
	}
}

func TestActivityDetailManualWorkout(t *testing.T) {
	s := newStack(t)
	putProfileOK(t, s, `{"maxHr":200}`, http.StatusNoContent)
	prior := workoutReply(t, s, workoutBody(t, map[string]any{
		"clientId": "w_manual_prior", "sportId": "run", "sportFamily": "distance",
		"state": "finished", "startedAt": "2026-12-05T04:00:00Z", "endedAt": "2026-12-05T04:30:00Z",
		"distanceM": 4000, "events": []any{}, "peakHrByRound": []any{},
		"laps": []any{}, "pauses": []any{},
	}), "w_manual_prior")
	priorID, _ := prior["id"].(string)
	if priorID == "" {
		t.Fatalf("prior workout reply = %+v", prior)
	}
	day := health.Day(2026, time.December, 6)
	start := day.Add(10 * time.Hour)
	end := start.Add(30 * time.Minute)
	rec := postActivity(t, s, appClient, map[string]any{
		"dayKey": "2026-12-06", "start": start.Format(time.RFC3339),
		"end": end.Format(time.RFC3339), "sportId": "run",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("manual create status %d: %s", rec.Code, rec.Body.String())
	}
	var created activityRowJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created manual row: %v", err)
	}
	if !regexp.MustCompile(`^man_[0-9a-f]{16}$`).MatchString(created.ID) {
		t.Fatalf("manual id = %q", created.ID)
	}
	body, raw := decodeActivityDetail(t, s, created.ID)
	if body.ID != created.ID || body.Kind != "workout" || body.DayKey != "2026-12-06" ||
		body.StartedAt != formatUTC(start) || body.EndedAt != formatUTC(end) ||
		body.DurationSec != 1800 || body.SportType != 0 || body.SportName != "" ||
		body.Source != "recorded" || body.CaloriesEstimated || body.HasDetail {
		t.Fatalf("manual detail = %+v", body)
	}
	if string(raw["zones"]) != "[]" || string(raw["splits"]) != "null" ||
		string(raw["sets"]) != "null" || string(raw["rounds"]) != "null" ||
		body.Calories != nil || body.AvgHr != nil || body.TrainingLoad != nil || body.LoadUsual != nil {
		t.Fatalf("manual derived = zones:%s splits:%s sets:%s rounds:%s %+v",
			raw["zones"], raw["splits"], raw["sets"], raw["rounds"], body)
	}
	if body.WeekSessions != 2 {
		t.Fatalf("manual weekSessions = %d, want 2", body.WeekSessions)
	}
	if body.CompareToLast == nil || body.CompareToLast.ID != priorID || body.CompareToLast.DayKey != "2026-12-05" ||
		body.CompareToLast.DistanceM == nil || *body.CompareToLast.DistanceM != 4000 ||
		body.CompareToLast.PaceDeltaSec != nil || body.CompareToLast.AvgHrDelta != nil ||
		body.CompareToLast.LiftedKgDelta != nil || body.CompareToLast.Label != nil {
		t.Fatalf("manual compare = %+v, prior %s", body.CompareToLast, priorID)
	}
}

func TestRecoveryTimeIgnoresDeletedWorkout(t *testing.T) {
	s := newStack(t)
	seedRecoverySession(t, s)
	sixtyOne := 61

	startA := time.Date(2026, 12, 6, 4, 0, 0, 0, time.UTC)
	idA, trackA := seedRecoveryWorkout(t, s, startA)
	seedRecoverySamples(t, s, trackA, startA,
		recoverySampleSeed{at: startA, bpm: 100},
		recoverySampleSeed{at: startA.Add(30 * time.Minute), bpm: 140},
	)
	seedRecoveryEffect(t, s, startA.Add(30*time.Minute), &sixtyOne, false)

	startB := time.Date(2026, 12, 6, 5, 0, 0, 0, time.UTC)
	idB, trackB := seedRecoveryWorkout(t, s, startB)
	endB := startB.Add(30 * time.Minute)
	seedRecoverySamples(t, s, trackB, startB,
		recoverySampleSeed{at: startB, bpm: 100},
		recoverySampleSeed{at: endB, bpm: 140},
	)
	seedRecoveryEffect(t, s, endB, &sixtyOne, false)
	if rec := deleteActivity(t, s, appClient, idB); rec.Code != http.StatusNoContent {
		t.Fatalf("delete recovery workout %s: %d %s", idB, rec.Code, rec.Body.String())
	}

	body := decodeRecoveryTime(t, s, "date=2026-12-06")
	if body.WorkoutID == nil || *body.WorkoutID != idA ||
		body.WindowHours == nil || *body.WindowHours != 2 ||
		body.ReadyAt == nil || *body.ReadyAt != "2026-12-06T05:31:00Z" {
		t.Fatalf("recovery after delete = %+v, want workout %s", body, idA)
	}
	figures, err := s.db.WorkoutRecovery(t.Context(), startB)
	if err != nil {
		t.Fatalf("WorkoutRecovery: %v", err)
	}
	if figures.RecoveryHours != nil || figures.HRDropBpm != nil {
		t.Fatalf("deleted WorkoutRecovery = %+v, want empty", figures)
	}
}

func TestDistanceDropsDeletedPhoneWorkout(t *testing.T) {
	s := newStack(t)
	day := health.Day(2026, time.November, 30)
	workoutStart := day.Add(11 * time.Hour)
	workoutEnd := workoutStart.Add(2 * time.Minute)
	reply := workoutReply(t, s, workoutBody(t, map[string]any{
		"clientId": "w_distance_delete", "sportId": "run", "sportFamily": "distance",
		"state": "finished", "startedAt": workoutStart.UTC().Format(time.RFC3339),
		"endedAt": workoutEnd.UTC().Format(time.RFC3339), "pauses": []any{},
		"samples": []any{
			map[string]any{"ts": workoutStart.UTC().Format(time.RFC3339), "lat": 12.97, "lng": 77.59, "distanceM": 0},
			map[string]any{"ts": workoutStart.Add(time.Minute).UTC().Format(time.RFC3339), "lat": 12.98, "lng": 77.59, "distanceM": 90},
		},
	}), "w_distance_delete")
	id, _ := reply["id"].(string)
	if id == "" {
		t.Fatalf("workout id missing in %+v", reply)
	}
	uploadFloors(t, s, "distance-delete-strap", workoutStart, workoutStart.Add(time.Hour), "",
		distanceRecord(4000))
	before := decodeDistanceRoute(t, s, "date=2026-11-30")
	if before.TotalM == nil || *before.TotalM != 90 ||
		len(before.Hourly) != 1 || before.Hourly[0] != (distanceRouteHour{Hour: 11, RouteM: 90}) ||
		len(before.RouteIDs) != 1 || before.RouteIDs[0] != id {
		t.Fatalf("distance before delete = %+v", before)
	}
	if rec := deleteActivity(t, s, appClient, id); rec.Code != http.StatusNoContent {
		t.Fatalf("delete phone workout: %d %s", rec.Code, rec.Body.String())
	}
	after := decodeDistanceRoute(t, s, "date=2026-11-30")
	if after.TotalM == nil || *after.TotalM != 40 ||
		len(after.Hourly) != 1 || after.Hourly[0] != (distanceRouteHour{Hour: 11, RouteM: 0, StrapM: 40}) ||
		len(after.RouteIDs) != 0 {
		t.Fatalf("distance after delete = %+v", after)
	}
}

func TestDistanceClampsTrimmedPhoneWorkout(t *testing.T) {
	s := newStack(t)
	day := health.Day(2026, time.December, 1)
	workoutStart := day.Add(11 * time.Hour)
	workoutEnd := workoutStart.Add(10 * time.Minute)
	reply := workoutReply(t, s, workoutBody(t, map[string]any{
		"clientId": "w_distance_trim", "sportId": "run", "sportFamily": "distance",
		"state": "finished", "startedAt": workoutStart.UTC().Format(time.RFC3339),
		"endedAt": workoutEnd.UTC().Format(time.RFC3339), "pauses": []any{},
		"samples": []any{
			map[string]any{"ts": workoutStart.UTC().Format(time.RFC3339), "lat": 12.97, "lng": 77.59, "distanceM": 0},
			map[string]any{"ts": workoutEnd.UTC().Format(time.RFC3339), "lat": 12.98, "lng": 77.59, "distanceM": 100},
		},
	}), "w_distance_trim")
	id, _ := reply["id"].(string)
	if id == "" {
		t.Fatalf("workout id missing in %+v", reply)
	}
	uploadFloors(t, s, "distance-trim-strap", workoutStart, workoutStart.Add(time.Hour), "",
		distanceRecord(4000))
	trimStart := workoutStart.Add(3 * time.Minute)
	trimEnd := workoutStart.Add(8 * time.Minute)
	if rec := patchActivity(t, s, appClient, id,
		fmt.Sprintf(`{"start":%q,"end":%q}`, trimStart.UTC().Format(time.RFC3339), trimEnd.UTC().Format(time.RFC3339))); rec.Code != http.StatusNoContent {
		t.Fatalf("trim phone workout: %d %s", rec.Code, rec.Body.String())
	}
	body := decodeDistanceRoute(t, s, "date=2026-12-01")
	if body.TotalM == nil || *body.TotalM != 90 ||
		len(body.Hourly) != 1 || body.Hourly[0] != (distanceRouteHour{Hour: 11, RouteM: 50, StrapM: 40}) ||
		len(body.RouteIDs) != 1 || body.RouteIDs[0] != id {
		t.Fatalf("trimmed distance = %+v", body)
	}
}

func TestActivitiesListTrainingLoadAndLoadVsUsual(t *testing.T) {
	s := newStack(t)
	putProfileOK(t, s, `{"birthDate":"1990-01-01","sex":"male","maxHr":200}`, http.StatusNoContent)
	seedActivityDetailSession(t, s)
	seedWorkoutLoadSamples := func(start time.Time, sportType int) string {
		track := start.Unix()
		seedDetailWorkout(t, s, start, start.Add(12*time.Hour), sportType, &track, nil, nil, true)
		if _, err := s.sql.Exec(t.Context(), `INSERT INTO workout_hr_samples
			(track_id, workout_started_at, sampled_at, bpm, session_id, observed_at)
			SELECT $1::bigint, $2::timestamptz, $2::timestamptz + g * interval '1 minute', 120, 'detail-session', $2::timestamptz
			FROM generate_series(0, 719) g`, track, start); err != nil {
			t.Fatalf("seed workout hr samples: %v", err)
		}
		return "w" + strconv.FormatInt(start.Unix(), 10)
	}
	priorStart := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	if id := seedWorkoutLoadSamples(priorStart, 92); id == "" {
		t.Fatal("empty prior workout id")
	}
	currentStart := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	currentID := seedWorkoutLoadSamples(currentStart, 92)

	manualRec := postActivity(t, s, appClient, map[string]any{
		"dayKey": "2026-12-06", "start": "2026-12-06T06:00:00Z",
		"end": "2026-12-06T06:30:00Z", "sportId": "run",
	})
	if manualRec.Code != http.StatusOK {
		t.Fatalf("manual create status %d: %s", manualRec.Code, manualRec.Body.String())
	}
	var created activityRowJSON
	if err := json.Unmarshal(manualRec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode manual: %v", err)
	}
	if _, err := s.sql.Exec(t.Context(), `INSERT INTO daily_metrics (day_key, resting_hr)
		VALUES ('2026-12-05', 60), ('2026-12-06', 60)
		ON CONFLICT (day_key) DO UPDATE SET resting_hr = EXCLUDED.resting_hr`); err != nil {
		t.Fatalf("seed daily metrics: %v", err)
	}

	rows := activityList(t, s, dashboardClient, "2026-12-06")
	loaded, ok := activityByID(t, rows, currentID)
	if !ok || loaded.TrainingLoad == nil || *loaded.TrainingLoad <= 0 ||
		loaded.LoadVsUsual == nil || *loaded.LoadVsUsual != 1 {
		t.Fatalf("list load row = %+v (found=%v), want positive trainingLoad and loadVsUsual 1", loaded, ok)
	}
	manual, ok := activityByID(t, rows, created.ID)
	if !ok || manual.TrainingLoad != nil || manual.LoadVsUsual != nil {
		t.Fatalf("list manual row = %+v (found=%v), want null loads", manual, ok)
	}
	detail, _ := decodeActivityDetail(t, s, currentID)
	if detail.TrainingLoad == nil || *detail.TrainingLoad != *loaded.TrainingLoad ||
		detail.LoadUsual == nil || *detail.LoadUsual != *loaded.TrainingLoad {
		t.Fatalf("detail load = %+v, list load = %+v", detail, loaded)
	}
}

func TestRecoveryTimeUsesServedWorkoutBounds(t *testing.T) {
	s := newStack(t)
	seedRecoverySession(t, s)
	sixtyOne := 61
	start := time.Date(2026, 12, 6, 4, 0, 0, 0, time.UTC)
	id, track := seedRecoveryWorkout(t, s, start)
	seedRecoverySamples(t, s, track, start,
		recoverySampleSeed{at: start, bpm: 100},
		recoverySampleSeed{at: start.Add(30 * time.Minute), bpm: 140},
		recoverySampleSeed{at: start.Add(40 * time.Minute), bpm: 130},
	)
	seedRecoveryEffect(t, s, start.Add(30*time.Minute), &sixtyOne, false)

	afterEffect := start.Add(40 * time.Minute)
	trimAfter := fmt.Sprintf(`{"start":%q,"end":%q}`,
		afterEffect.Format(time.RFC3339), start.Add(50*time.Minute).Format(time.RFC3339))
	if rec := patchActivity(t, s, appClient, id, trimAfter); rec.Code != http.StatusNoContent {
		t.Fatalf("trim after effect: %d %s", rec.Code, rec.Body.String())
	}
	body := decodeRecoveryTime(t, s, "date=2026-12-06")
	if body.WorkoutID != nil || body.WindowHours != nil || body.ReadyAt != nil {
		t.Fatalf("recovery with served start after effect = %+v, want null", body)
	}

	beforeEffect := start.Add(20 * time.Minute)
	trimBefore := fmt.Sprintf(`{"start":%q,"end":%q}`,
		beforeEffect.Format(time.RFC3339), start.Add(50*time.Minute).Format(time.RFC3339))
	if rec := patchActivity(t, s, appClient, id, trimBefore); rec.Code != http.StatusNoContent {
		t.Fatalf("trim before effect: %d %s", rec.Code, rec.Body.String())
	}
	body = decodeRecoveryTime(t, s, "date=2026-12-06")
	if body.WorkoutID == nil || *body.WorkoutID != id ||
		body.WindowHours == nil || *body.WindowHours != 2 {
		t.Fatalf("recovery with served start before effect = %+v, want workout %s", body, id)
	}
	figures, err := s.db.WorkoutRecovery(t.Context(), start)
	if err != nil {
		t.Fatalf("WorkoutRecovery: %v", err)
	}
	if figures.RecoveryHours == nil || *figures.RecoveryHours != 2 {
		t.Fatalf("trimmed WorkoutRecovery = %+v, want recoveryHours 2", figures)
	}
}
