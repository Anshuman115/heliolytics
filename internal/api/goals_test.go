package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/auth"
	"github.com/Anshuman115/heliolytics/internal/health"
)

func goalsMux(t *testing.T, keys auth.KeySet) http.Handler {
	t.Helper()
	return newMux(testStore(t), testConfig(keys), (&stubIngest{}).run, (&stubProfile{}).update, newFakeNonces())
}

func putGoals(t *testing.T, handler http.Handler, keys auth.KeySet, body string) *httptest.ResponseRecorder {
	t.Helper()
	raw := []byte(body)
	req := httptest.NewRequest(http.MethodPut, "/api/goals", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	signRequest(t, keys, "phone", req, raw)
	return serve(handler, req)
}

func getGoals(t *testing.T, handler http.Handler, keys auth.KeySet) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/goals", nil)
	signRequest(t, keys, "web", req, nil)
	return serve(handler, req)
}

const validGoalsBody = `{"steps":8000,"sleepMin":480,"activeHours":8,"workoutsPerWeek":4,"activeKcal":500}`

func TestGoalsPutRoundTripsAndReplaces(t *testing.T) {
	keys := testKeys()
	handler := goalsMux(t, keys)

	if recorder := putGoals(t, handler, keys, validGoalsBody); recorder.Code != http.StatusNoContent {
		t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
	}
	if recorder := putGoals(t, handler, keys, `{"steps":1000,"sleepMin":300,"activeHours":1,"workoutsPerWeek":1,"activeKcal":100}`); recorder.Code != http.StatusNoContent {
		t.Fatalf("second status = %d body = %s", recorder.Code, recorder.Body.String())
	}

	recorder := getGoals(t, handler, keys)
	if recorder.Code != http.StatusOK {
		t.Fatalf("get status = %d body = %s", recorder.Code, recorder.Body.String())
	}
	var body struct {
		Steps           *int `json:"steps"`
		SleepMin        *int `json:"sleepMin"`
		ActiveHours     *int `json:"activeHours"`
		WorkoutsPerWeek *int `json:"workoutsPerWeek"`
		ActiveKcal      *int `json:"activeKcal"`
		Suggested       any  `json:"suggested"`
	}
	decodeJSON(t, recorder, &body)
	if body.Steps == nil || *body.Steps != 1000 || body.SleepMin == nil || *body.SleepMin != 300 ||
		body.ActiveHours == nil || *body.ActiveHours != 1 || body.WorkoutsPerWeek == nil || *body.WorkoutsPerWeek != 1 ||
		body.ActiveKcal == nil || *body.ActiveKcal != 100 {
		t.Fatalf("saved goals = %+v, want the second replacement", body)
	}
}

func TestGoalsGetEmptyAndLimitsAlwaysPresent(t *testing.T) {
	keys := testKeys()
	recorder := getGoals(t, goalsMux(t, keys), keys)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
	}
	var body struct {
		Steps           any `json:"steps"`
		SleepMin        any `json:"sleepMin"`
		ActiveHours     any `json:"activeHours"`
		WorkoutsPerWeek any `json:"workoutsPerWeek"`
		ActiveKcal      any `json:"activeKcal"`
		Suggested       any `json:"suggested"`
		Limits          map[string]struct {
			Min  int `json:"min"`
			Max  int `json:"max"`
			Step int `json:"step"`
		} `json:"limits"`
	}
	decodeJSON(t, recorder, &body)
	for name, value := range map[string]any{
		"steps": body.Steps, "sleepMin": body.SleepMin, "activeHours": body.ActiveHours,
		"workoutsPerWeek": body.WorkoutsPerWeek, "activeKcal": body.ActiveKcal, "suggested": body.Suggested,
	} {
		if value != nil {
			t.Fatalf("%s = %v, want null", name, value)
		}
	}
	want := map[string][3]int{
		"steps": {1000, 50000, 500}, "sleepMin": {300, 720, 15}, "activeHours": {1, 24, 1},
		"workoutsPerWeek": {1, 14, 1}, "activeKcal": {100, 2000, 50},
	}
	if len(body.Limits) != len(want) {
		t.Fatalf("limits keys = %v", body.Limits)
	}
	for name, limit := range body.Limits {
		w := want[name]
		if limit.Min != w[0] || limit.Max != w[1] || limit.Step != w[2] {
			t.Fatalf("%s limit = %+v, want min %d max %d step %d", name, limit, w[0], w[1], w[2])
		}
	}
}

func TestGoalsPutAcceptsEveryEndpoint(t *testing.T) {
	keys := testKeys()
	cases := []string{
		`{"steps":1000,"sleepMin":300,"activeHours":1,"workoutsPerWeek":1,"activeKcal":100}`,
		`{"steps":50000,"sleepMin":720,"activeHours":24,"workoutsPerWeek":14,"activeKcal":2000}`,
	}
	for _, body := range cases {
		handler := goalsMux(t, keys)
		if recorder := putGoals(t, handler, keys, body); recorder.Code != http.StatusNoContent {
			t.Fatalf("%s status = %d body = %s", body, recorder.Code, recorder.Body.String())
		}
	}
}

func TestGoalsPutRejectsOutOfRangeWithoutChangingOthers(t *testing.T) {
	keys := testKeys()
	handler := goalsMux(t, keys)
	if recorder := putGoals(t, handler, keys, validGoalsBody); recorder.Code != http.StatusNoContent {
		t.Fatalf("seed status = %d body = %s", recorder.Code, recorder.Body.String())
	}

	bad := []string{
		`{"steps":10250,"sleepMin":480,"activeHours":8,"workoutsPerWeek":4,"activeKcal":500}`,
		`{"steps":999,"sleepMin":480,"activeHours":8,"workoutsPerWeek":4,"activeKcal":500}`,
		`{"steps":50500,"sleepMin":480,"activeHours":8,"workoutsPerWeek":4,"activeKcal":500}`,
		`{"steps":8000,"sleepMin":480,"activeHours":8,"workoutsPerWeek":4}`,
		`{"steps":8000,"sleepMin":null,"activeHours":8,"workoutsPerWeek":4,"activeKcal":500}`,
		`{}`,
		`{"steps":"8000","sleepMin":480,"activeHours":8,"workoutsPerWeek":4,"activeKcal":500}`,
		`{"steps":8000,"sleepMin":480,"activeHours":8,"workoutsPerWeek":4,"activeKcal":500.5}`,
		`{"steps":8000,"sleepMin":480,"activeHours":25,"workoutsPerWeek":4,"activeKcal":500}`,
		`{"steps":8000,"sleepMin":480,"activeHours":8,"workoutsPerWeek":15,"activeKcal":500}`,
	}
	for _, body := range bad {
		recorder := putGoals(t, handler, keys, body)
		if recorder.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s status = %d body = %s", body, recorder.Code, recorder.Body.String())
		}
		if code := errorCode(t, recorder); code != "goal_out_of_range" {
			t.Fatalf("%s code = %q", body, code)
		}
	}

	recorder := getGoals(t, handler, keys)
	var got struct {
		Steps           *int `json:"steps"`
		SleepMin        *int `json:"sleepMin"`
		ActiveHours     *int `json:"activeHours"`
		WorkoutsPerWeek *int `json:"workoutsPerWeek"`
		ActiveKcal      *int `json:"activeKcal"`
	}
	decodeJSON(t, recorder, &got)
	if got.Steps == nil || *got.Steps != 8000 || got.SleepMin == nil || *got.SleepMin != 480 ||
		got.ActiveHours == nil || *got.ActiveHours != 8 || got.WorkoutsPerWeek == nil || *got.WorkoutsPerWeek != 4 ||
		got.ActiveKcal == nil || *got.ActiveKcal != 500 {
		t.Fatalf("rejected writes changed the saved goals: %+v", got)
	}
}

func TestGoalsPutRejectsMalformedBody(t *testing.T) {
	keys := testKeys()
	handler := goalsMux(t, keys)
	cases := []string{
		`[]`,
		`{"steps":8000,"sleepMin":480,"activeHours":8,"workoutsPerWeek":4,"activeKcal":500,"extra":1}`,
		`{"steps":8000,"steps":9000,"sleepMin":480,"activeHours":8,"workoutsPerWeek":4,"activeKcal":500}`,
		`not json`,
	}
	for _, body := range cases {
		recorder := putGoals(t, handler, keys, body)
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("%s status = %d body = %s", body, recorder.Code, recorder.Body.String())
		}
		if code := errorCode(t, recorder); code != "invalid_body" {
			t.Fatalf("%s code = %q", body, code)
		}
	}
}

func TestGoalsSuggestionsAreSeparateFromSavedTargets(t *testing.T) {
	keys := testKeys()
	st := testStore(t)
	handler := newMux(st, testConfig(keys), (&stubIngest{}).run, (&stubProfile{}).update, newFakeNonces())

	recorder := getGoals(t, handler, keys)
	var empty struct {
		Suggested any `json:"suggested"`
	}
	decodeJSON(t, recorder, &empty)
	if empty.Suggested != nil {
		t.Fatalf("suggested without history = %v, want null", empty.Suggested)
	}

	seed(t, st, `INSERT INTO daily_metrics (day_key, steps) VALUES
		($1::date, 10000), ($2::date, 6000)`,
		health.DayOf(time.Now()).AddDate(0, 0, -1).Format(health.DateLayout),
		health.DayOf(time.Now()).AddDate(0, 0, -2).Format(health.DateLayout))

	recorder = getGoals(t, handler, keys)
	var body struct {
		Suggested *struct {
			Steps *int `json:"steps"`
		} `json:"suggested"`
		Steps any `json:"steps"`
	}
	decodeJSON(t, recorder, &body)
	if body.Suggested == nil || body.Suggested.Steps == nil || *body.Suggested.Steps != 8000 {
		t.Fatalf("steps suggestion = %+v, want 8000", body.Suggested)
	}
	if body.Steps != nil {
		t.Fatalf("reading suggestions saved a target: %v", body.Steps)
	}
}

func TestGoalsWebWriteIsForbidden(t *testing.T) {
	keys := testKeys()
	handler := goalsMux(t, keys)
	body := []byte(validGoalsBody)
	req := httptest.NewRequest(http.MethodPut, "/api/goals", strings.NewReader(validGoalsBody))
	req.Header.Set("Content-Type", "application/json")
	signRequest(t, keys, "web", req, body)
	recorder := serve(handler, req)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
	}
	if code := errorCode(t, recorder); code != "forbidden" {
		t.Fatalf("code = %q", code)
	}
}
