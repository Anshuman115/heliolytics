package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/auth"
	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store"
)

func seedSession(t *testing.T, st *store.Store, id string) {
	t.Helper()
	seed(t, st, `INSERT INTO sync_sessions (session_id, device_mac, started_at, ended_at, catalog)
		VALUES ($1, '02:00:00:00:00:01', '2026-09-30T00:00:00Z', '2026-10-02T00:00:00Z', '{"chunked":[]}'::jsonb)`, id)
}

func TestDailyMetricsKeepsNullsAndZeros(t *testing.T) {
	st := testStore(t)
	mux := newMux(st, testConfig(), (&stubIngest{}).run, (&stubProfile{}).update, fakeDevices{})

	seed(t, st, `INSERT INTO daily_metrics
		(day_key, steps, avg_hr, pai_score, workout_calories, trimp, spo2_n)
		VALUES ('2026-10-01', 0, NULL, 0, 0, 12.34, 0)`)
	seed(t, st, `INSERT INTO daily_metrics
		(day_key, readiness, readiness_components)
		VALUES ('2026-10-02', 42, '{"status":"scored","score":42,"raw":50,"baselineNights":20,"components":[],"flags":[]}'::jsonb)`)
	seed(t, st, `INSERT INTO daily_energy (day_key, total_kcal, minutes_with_data)
		VALUES ('2026-10-02', 1234, 100)`)

	req := httptest.NewRequest(http.MethodGet, "/api/daily-metrics?from=2026-10-01&to=2026-10-03", nil)
	authorize(req, auth.ClientDashboard)
	recorder := serve(mux, req)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
	}

	var body struct {
		Days []map[string]any `json:"days"`
	}
	decodeJSON(t, recorder, &body)
	if len(body.Days) != 2 {
		t.Fatalf("days = %d, want 2", len(body.Days))
	}

	first := body.Days[0]
	if first["dayKey"] != "2026-10-01" {
		t.Fatalf("first day = %v", first["dayKey"])
	}
	if steps, ok := first["steps"].(float64); !ok || steps != 0 {
		t.Fatalf("steps = %v, want 0", first["steps"])
	}
	if first["avgHr"] != nil {
		t.Fatalf("avgHr = %v, want null", first["avgHr"])
	}
	if pai, ok := first["paiScore"].(float64); !ok || pai != 0 {
		t.Fatalf("paiScore = %v, want 0", first["paiScore"])
	}
	if calories, ok := first["workoutCalories"].(float64); !ok || calories != 0 {
		t.Fatalf("workoutCalories = %v, want 0", first["workoutCalories"])
	}
	if load, ok := first["trainingLoad"].(float64); !ok || load != 12.3 {
		t.Fatalf("trainingLoad = %v, want 12.3", first["trainingLoad"])
	}
	if samples, ok := first["spo2Samples"].(float64); !ok || samples != 0 {
		t.Fatalf("spo2Samples = %v, want 0", first["spo2Samples"])
	}
	for _, day := range body.Days {
		for _, key := range []string{"readiness", "readinessBand", "verdict", "strapReadiness"} {
			if value, present := day[key]; !present || value != nil {
				t.Fatalf("%s %s = %v (present=%v), want null without a strap score", day["dayKey"], key, value, present)
			}
		}
		if day["readinessStatus"] != "no_data" {
			t.Fatalf("%s readinessStatus = %v", day["dayKey"], day["readinessStatus"])
		}
	}
	if _, present := first["timeInBedMins"]; !present {
		t.Fatal("timeInBedMins key missing")
	}
	if value, present := first["dayCaloriesKcal"]; !present || value != nil {
		t.Fatalf("dayCaloriesKcal = %v (present=%v), want null", value, present)
	}

	second := body.Days[1]
	if kcal, ok := second["dayCaloriesKcal"].(float64); !ok || kcal != 1234 {
		t.Fatalf("dayCaloriesKcal = %v, want 1234", second["dayCaloriesKcal"])
	}
	want := map[string]any{"status": "no_data", "baselineNights": 20.0, "components": []any{}, "flags": []any{}}
	if !reflect.DeepEqual(second["readinessComponents"], want) {
		t.Fatalf("readinessComponents = %v, want %v", second["readinessComponents"], want)
	}
}

func TestSleepChoosesLongestMainAndSeparatesNaps(t *testing.T) {
	st := testStore(t)
	seedSession(t, st, "sleep-session")
	seed(t, st, `INSERT INTO sleep_sessions
		(started_at, ended_at, day_key, is_nap, score, total_mins, deep_mins, rem_mins, light_mins, wake_mins,
		 stages, stages_truncated, observed_at, session_id)
		VALUES
		('2026-09-30T20:00:00Z', '2026-10-01T00:32:00Z', '2026-10-01', false, 70, 272, 60, 40, 172, 0,
		 '[]'::jsonb, false, '2026-10-01T01:00:00Z', 'sleep-session'),
		('2026-10-01T13:00:00Z', '2026-10-01T19:40:00Z', '2026-10-01', false, 88, 400, 100, 100, 200, 10,
		 '[{"start":"2026-10-01T13:00:00Z","end":"2026-10-01T14:00:00Z","type":5}]'::jsonb, true,
		 '2026-10-01T20:00:00Z', 'sleep-session'),
		('2026-10-01T07:00:00Z', '2026-10-01T08:08:00Z', '2026-10-01', true, 55, 68, 10, 10, 48, 0,
		 '[]'::jsonb, false, '2026-10-01T09:00:00Z', 'sleep-session')`)

	mux := newMux(st, testConfig(), (&stubIngest{}).run, (&stubProfile{}).update, fakeDevices{})
	req := httptest.NewRequest(http.MethodGet, "/api/sleep?from=2026-10-01&to=2026-10-01", nil)
	authorize(req, auth.ClientApp)
	recorder := serve(mux, req)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
	}

	var body struct {
		Days []struct {
			DayKey string `json:"dayKey"`
			Main   *struct {
				ID              string  `json:"id"`
				TotalMins       float64 `json:"totalMins"`
				StagesTruncated bool    `json:"stagesTruncated"`
				Stages          []struct {
					Type float64 `json:"type"`
				} `json:"stages"`
			} `json:"main"`
			Naps []struct {
				ID        string   `json:"id"`
				Score     *float64 `json:"score"`
				TotalMins float64  `json:"totalMins"`
			} `json:"naps"`
		} `json:"days"`
	}
	decodeJSON(t, recorder, &body)
	if len(body.Days) != 1 {
		t.Fatalf("days = %d, want 1", len(body.Days))
	}
	day := body.Days[0]
	if day.Main == nil || day.Main.TotalMins != 400 {
		t.Fatalf("main = %+v, want the 400-minute session", day.Main)
	}
	wantMainID := fmt.Sprintf("s20261001m%d", time.Date(2026, 10, 1, 13, 0, 0, 0, time.UTC).Unix())
	if day.Main.ID != wantMainID {
		t.Fatalf("main id = %q, want %q", day.Main.ID, wantMainID)
	}
	if !day.Main.StagesTruncated || len(day.Main.Stages) != 1 || day.Main.Stages[0].Type != 5 {
		t.Fatalf("stages = %+v truncated=%v", day.Main.Stages, day.Main.StagesTruncated)
	}
	if len(day.Naps) != 1 || day.Naps[0].TotalMins != 68 {
		t.Fatalf("naps = %+v", day.Naps)
	}
	wantNapID := fmt.Sprintf("s20261001n%d", time.Date(2026, 10, 1, 7, 0, 0, 0, time.UTC).Unix())
	if day.Naps[0].ID != wantNapID {
		t.Fatalf("nap id = %q, want %q", day.Naps[0].ID, wantNapID)
	}
	if day.Naps[0].Score != nil {
		t.Fatalf("nap score = %v, want null", *day.Naps[0].Score)
	}
}

func TestActivitiesAreOrderedAndKeepNulls(t *testing.T) {
	st := testStore(t)
	seedSession(t, st, "activity-session")
	seed(t, st, `INSERT INTO activities
		(started_at, kind, ended_at, sport_type, sport_name, calories, avg_hr, max_hr, min_hr, steps,
		 has_detail, observed_at, session_id)
		VALUES
		('2026-10-01T09:00:00Z', 'workout', '2026-10-01T10:00:00Z', 1, 'Running', NULL, NULL, NULL, NULL, NULL,
		 true, '2026-10-01T11:00:00Z', 'activity-session'),
		('2026-10-01T06:00:00Z', 'auto', '2026-10-01T06:45:00Z', 0, 'Walk', 0, 90, 110, 80, 4100,
		 false, '2026-10-01T11:00:00Z', 'activity-session')`)

	mux := newMux(st, testConfig(), (&stubIngest{}).run, (&stubProfile{}).update, fakeDevices{})
	req := httptest.NewRequest(http.MethodGet, "/api/activities?from=2026-10-01&to=2026-10-01", nil)
	authorize(req, auth.ClientDashboard)
	recorder := serve(mux, req)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
	}

	var body struct {
		Activities []struct {
			ID          string   `json:"id"`
			Kind        string   `json:"kind"`
			SportName   string   `json:"sportName"`
			DurationSec float64  `json:"durationSec"`
			Calories    *float64 `json:"calories"`
			AvgHr       *float64 `json:"avgHr"`
			Steps       *float64 `json:"steps"`
			HasDetail   bool     `json:"hasDetail"`
			Auto        *bool    `json:"auto"`
		} `json:"activities"`
	}
	decodeJSON(t, recorder, &body)
	if len(body.Activities) != 2 {
		t.Fatalf("activities = %d, want 2", len(body.Activities))
	}
	auto, workout := body.Activities[0], body.Activities[1]
	if auto.Kind != "auto" || auto.DurationSec != 2700 || auto.ID != "u1790834400" {
		t.Fatalf("auto = %+v", auto)
	}
	if auto.Auto == nil || !*auto.Auto {
		t.Fatalf("auto flag = %v, want true", auto.Auto)
	}
	if workout.Auto == nil || *workout.Auto {
		t.Fatalf("workout auto flag = %v, want false", workout.Auto)
	}
	if auto.Calories == nil || *auto.Calories != 0 {
		t.Fatalf("auto calories = %v, want 0", auto.Calories)
	}
	if workout.Kind != "workout" || workout.DurationSec != 3600 || !workout.HasDetail || workout.ID != "w1790845200" {
		t.Fatalf("workout = %+v", workout)
	}
	if workout.Calories != nil || workout.AvgHr != nil || workout.Steps != nil {
		t.Fatalf("workout nulls lost: %+v", workout)
	}
}

func TestActivityFiltersParseAndMatch(t *testing.T) {
	parseCases := []struct {
		target    string
		sport     *string
		sportType *int
		code      string
	}{
		{"/api/activities", nil, nil, ""},
		{"/api/activities?sport=run", new("run"), nil, ""},
		{"/api/activities?sportType=1", nil, new(1), ""},
		{"/api/activities?sport=run&sportType=2", new("run"), new(2), ""},
		{"/api/activities?sportType=run", nil, nil, "invalid_parameter"},
		{"/api/activities?sportType=", nil, nil, "invalid_parameter"},
		{"/api/activities?sportType=1&sportType=2", nil, nil, "invalid_parameter"},
		{"/api/activities?sport=", nil, nil, "invalid_parameter"},
		{"/api/activities?sport=run&sport=ride", nil, nil, "invalid_parameter"},
	}
	for _, tc := range parseCases {
		t.Run(tc.target, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, tc.target, nil)
			sport, sportType, failure := activityFilters(r)
			if tc.code != "" {
				if failure == nil || failure.Code != tc.code || failure.Status != http.StatusBadRequest {
					t.Fatalf("failure = %+v, want 400 %s", failure, tc.code)
				}
				return
			}
			if failure != nil {
				t.Fatalf("unexpected failure: %+v", failure)
			}
			if !sameStringPointer(sport, tc.sport) || !sameIntPointer(sportType, tc.sportType) {
				t.Fatalf("got sport=%v sportType=%v, want %v/%v", sport, sportType, tc.sport, tc.sportType)
			}
		})
	}

	phone := store.ActivityMetric{SportID: new("run"), Row: health.ActivityRow{Kind: health.KindWorkout}}
	strap := store.ActivityMetric{Row: health.ActivityRow{Kind: health.KindWorkout, SportType: 1}}
	auto := store.ActivityMetric{Row: health.ActivityRow{Kind: health.KindAuto, SportType: 2}}
	autoWalk := store.ActivityMetric{Row: health.ActivityRow{Kind: health.KindAuto, SportName: "Walk"}}
	keptRun := store.ActivityMetric{Row: health.ActivityRow{Kind: health.KindWorkout, SportName: "Run"}}
	cases := []struct {
		name      string
		metric    store.ActivityMetric
		sport     *string
		sportType *int
		want      bool
	}{
		{"none matches phone", phone, nil, nil, true},
		{"none matches strap", strap, nil, nil, true},
		{"sport matches phone", phone, new("run"), nil, true},
		{"sport ignores strap", strap, new("run"), nil, false},
		{"sportType matches strap", strap, nil, new(1), true},
		{"sportType matches auto", auto, nil, new(2), true},
		{"sportType ignores phone", phone, nil, new(0), false},
		{"both match sport", phone, new("run"), new(2), true},
		{"both match sportType", auto, new("run"), new(2), true},
		{"both miss", auto, new("run"), new(1), false},
		{"detected walk matches walk type", autoWalk, new("walk"), new(3), true},
		{"detected walk ignores run type", autoWalk, nil, new(1), false},
		{"kept detected run matches run type", keptRun, nil, new(1), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := matchesActivityFilters(tc.metric, tc.sport, tc.sportType); got != tc.want {
				t.Fatalf("matches = %v, want %v", got, tc.want)
			}
		})
	}
}

func sameStringPointer(got, want *string) bool {
	if got == nil || want == nil {
		return got == nil && want == nil
	}
	return *got == *want
}

func TestSeriesHasStableLabelsAndEqualArrays(t *testing.T) {
	st := testStore(t)
	seedSession(t, st, "series-session")
	seed(t, st, `INSERT INTO hrv_samples (sampled_at, rmssd_ms, session_id, observed_at)
		VALUES ('2026-10-01T02:00:00Z', 45.5, 'series-session', '2026-10-02T00:00:00Z')`)
	seed(t, st, `INSERT INTO stress_samples (sampled_at, source, stress, session_id, observed_at)
		VALUES ('2026-10-01T03:00:00Z', '0x13', 30, 'series-session', '2026-10-02T00:00:00Z')`)

	mux := newMux(st, testConfig(), (&stubIngest{}).run, (&stubProfile{}).update, fakeDevices{})
	req := httptest.NewRequest(http.MethodGet, "/api/metrics/series?from=2026-10-01&to=2026-10-01", nil)
	authorize(req, auth.ClientDashboard)
	recorder := serve(mux, req)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
	}

	var body struct {
		Days []struct {
			DayKey  string    `json:"dayKey"`
			Metric  string    `json:"metric"`
			Offsets []float64 `json:"offsets"`
			Values  []float64 `json:"values"`
		} `json:"days"`
	}
	decodeJSON(t, recorder, &body)
	if len(body.Days) != 2 {
		t.Fatalf("days = %d, want two metric rows", len(body.Days))
	}
	if body.Days[0].Metric != "hrv" || body.Days[1].Metric != "stress" {
		t.Fatalf("metric order = %q, %q", body.Days[0].Metric, body.Days[1].Metric)
	}
	for _, day := range body.Days {
		if len(day.Offsets) != len(day.Values) || len(day.Offsets) == 0 {
			t.Fatalf("%s arrays offsets=%d values=%d", day.Metric, len(day.Offsets), len(day.Values))
		}
		if day.DayKey != "2026-10-01" {
			t.Fatalf("dayKey = %q", day.DayKey)
		}
	}
	if body.Days[0].Values[0] != 45.5 {
		t.Fatalf("hrv value = %v", body.Days[0].Values[0])
	}
}

func TestSleepRouteEmptyDatabaseReturnsEmptyList(t *testing.T) {
	mux := newMux(testStore(t), testConfig(), (&stubIngest{}).run, (&stubProfile{}).update, fakeDevices{})
	req := httptest.NewRequest(http.MethodGet, "/api/sleep?from=2026-10-01&to=2026-10-01", nil)
	authorize(req, auth.ClientDashboard)
	recorder := serve(mux, req)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d", recorder.Code)
	}
	if body := recorder.Body.String(); body == "{\"days\":null}\n" || body == "{\"days\":null}" {
		t.Fatalf("empty list serialized as null: %s", body)
	}
	var decoded struct {
		Days []any `json:"days"`
	}
	decodeJSON(t, recorder, &decoded)
	if decoded.Days == nil || len(decoded.Days) != 0 {
		t.Fatalf("days = %v, want []", decoded.Days)
	}
}

func TestMetricsCanceledRequestIsServiceUnavailable(t *testing.T) {
	h := &metricsHandler{st: testStore(t), now: time.Now}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest(http.MethodGet, "/api/daily-metrics?from=2026-10-01&to=2026-10-03", nil).WithContext(ctx)
	recorder := httptest.NewRecorder()
	h.days(recorder, req)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
	}
	if code := errorCode(t, recorder); code != "request_timeout" {
		t.Fatalf("code = %q", code)
	}
}
