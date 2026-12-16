package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/auth"
	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store"
)

func stepsMux(t *testing.T, keys auth.KeySet) (http.Handler, *store.Store) {
	t.Helper()
	st := testStore(t)
	handler := newMux(st, testConfig(keys), (&stubIngest{}).run, (&stubProfile{}).update, newFakeNonces())
	return handler, st
}

func getSteps(t *testing.T, handler http.Handler, keys auth.KeySet, target string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	signRequest(t, keys, "web", req, nil)
	return serve(handler, req)
}

type stepsBody struct {
	DayKey     string  `json:"dayKey"`
	Hourly     []int   `json:"hourly"`
	Goal       *int    `json:"goal"`
	GoalMetAt  *string `json:"goalMetAt"`
	UsualByNow *int    `json:"usualByNow"`
	Totals30   []struct {
		DayKey         string  `json:"dayKey"`
		Steps          int     `json:"steps"`
		Classification *string `json:"classification"`
	} `json:"totals30"`
	AsOfAt *string `json:"asOfAt"`
}

func seedSteps(t *testing.T, st *store.Store, session string, rows map[time.Time]int) {
	t.Helper()
	seedSession(t, st, session)
	for at, count := range rows {
		seed(t, st, `INSERT INTO step_samples (sampled_at, steps, session_id, observed_at)
			VALUES ($1, $2, $3, $1)`, at, count, session)
	}
}

func seedStepsGoal(t *testing.T, st *store.Store, steps int) {
	t.Helper()
	seed(t, st, `INSERT INTO goals (steps, sleep_min, active_hours, workouts_per_week, active_kcal)
		VALUES ($1, 480, 8, 4, 500)`, steps)
}

func TestStepsEmptyDay(t *testing.T) {
	keys := testKeys()
	handler, _ := stepsMux(t, keys)
	recorder := getSteps(t, handler, keys, "/api/steps?date=2026-11-05")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
	}
	var body stepsBody
	decodeJSON(t, recorder, &body)
	if body.DayKey != "2026-11-05" {
		t.Fatalf("dayKey = %q", body.DayKey)
	}
	if body.Hourly == nil || len(body.Hourly) != 0 {
		t.Fatalf("hourly = %v, want []", body.Hourly)
	}
	if body.AsOfAt != nil || body.GoalMetAt != nil || body.UsualByNow != nil {
		t.Fatalf("empty day carries values: %+v", body)
	}
	if body.Totals30 == nil || len(body.Totals30) != 0 {
		t.Fatalf("totals30 = %v, want []", body.Totals30)
	}
}

func TestStepsPopulatedDay(t *testing.T) {
	keys := testKeys()
	handler, st := stepsMux(t, keys)
	seedStepsGoal(t, st, 1000)
	seedSteps(t, st, "steps-day", map[time.Time]int{
		time.Date(2026, time.November, 4, 9, 0, 0, 0, health.IST):  400,
		time.Date(2026, time.November, 5, 6, 10, 0, 0, health.IST): 400,
		time.Date(2026, time.November, 5, 6, 20, 0, 0, health.IST): 400,
		time.Date(2026, time.November, 5, 9, 0, 0, 0, health.IST):  350,
	})
	recorder := getSteps(t, handler, keys, "/api/steps?date=2026-11-05")
	var body stepsBody
	decodeJSON(t, recorder, &body)
	if body.Goal == nil || *body.Goal != 1000 {
		t.Fatalf("goal = %v", body.Goal)
	}
	if len(body.Hourly) != 24 || body.Hourly[6] != 800 || body.Hourly[9] != 350 {
		t.Fatalf("hourly = %v", body.Hourly)
	}
	if body.GoalMetAt == nil || *body.GoalMetAt != "2026-11-05T03:30:00Z" {
		t.Fatalf("goalMetAt = %v, want 09:00 IST as 03:30Z", body.GoalMetAt)
	}
	if body.AsOfAt == nil || *body.AsOfAt != "2026-11-05T03:30:00Z" {
		t.Fatalf("asOfAt = %v", body.AsOfAt)
	}
	if len(body.Totals30) != 2 || body.Totals30[0].DayKey != "2026-11-04" || body.Totals30[1].Steps != 1150 {
		t.Fatalf("totals30 = %+v", body.Totals30)
	}
	if body.Totals30[0].Classification == nil || *body.Totals30[0].Classification != "low" {
		t.Fatalf("yesterday band = %v, want low", body.Totals30[0].Classification)
	}
	if body.Totals30[1].Classification == nil || *body.Totals30[1].Classification != "met" {
		t.Fatalf("today band = %v, want met", body.Totals30[1].Classification)
	}
}

func TestStepsCorrectionBelowGoalClearsGoalMetAt(t *testing.T) {
	keys := testKeys()
	handler, st := stepsMux(t, keys)
	seedStepsGoal(t, st, 1000)
	minute := time.Date(2026, time.November, 5, 7, 0, 0, 0, health.IST)
	seedSteps(t, st, "steps-met", map[time.Time]int{minute: 400, minute.Add(time.Minute): 400, minute.Add(2 * time.Minute): 400})
	var body stepsBody
	decodeJSON(t, getSteps(t, handler, keys, "/api/steps?date=2026-11-05"), &body)
	if body.GoalMetAt == nil {
		t.Fatal("goalMetAt is null above the goal")
	}
	seed(t, st, `UPDATE step_samples SET steps = 50 WHERE sampled_at = $1`, minute)
	decodeJSON(t, getSteps(t, handler, keys, "/api/steps?date=2026-11-05"), &body)
	if body.GoalMetAt != nil {
		t.Fatalf("goalMetAt = %v, want null after the correction", *body.GoalMetAt)
	}
}

func TestStepsInvalidDate(t *testing.T) {
	keys := testKeys()
	handler, _ := stepsMux(t, keys)
	for _, target := range []string{
		"/api/steps?date=2026-13-01",
		"/api/steps?date=nope",
		"/api/steps?date=2026-11-05&date=2026-11-06",
	} {
		recorder := getSteps(t, handler, keys, target)
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("%s status = %d", target, recorder.Code)
		}
		if code := errorCode(t, recorder); code != "invalid_date" {
			t.Fatalf("%s code = %q", target, code)
		}
	}
}

func TestStepsRejectsUnsignedAndWrongMethod(t *testing.T) {
	handler, _ := stepsMux(t, testKeys())
	unsigned := serve(handler, httptest.NewRequest(http.MethodGet, "/api/steps", nil))
	if unsigned.Code != http.StatusUnauthorized {
		t.Fatalf("unsigned status = %d", unsigned.Code)
	}
	wrong := serve(handler, httptest.NewRequest(http.MethodPost, "/api/steps", nil))
	if wrong.Code != http.StatusMethodNotAllowed {
		t.Fatalf("wrong method status = %d", wrong.Code)
	}
	if allow := wrong.Header().Get("Allow"); allow != http.MethodGet {
		t.Fatalf("allow = %q", allow)
	}
}
