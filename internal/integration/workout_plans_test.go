package integration

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/Anshuman115/heliolytics/internal/auth"
)

type workoutPlanBody struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Reps         int    `json:"reps"`
	RepDistanceM *int   `json:"repDistanceM"`
	RepSec       *int   `json:"repSec"`
	RestSec      int    `json:"restSec"`
	SportID      string `json:"sportId"`
}

type workoutPlansBody struct {
	Plans []workoutPlanBody `json:"plans"`
}

var workoutPlanIDPattern = regexp.MustCompile(`^wp_[0-9a-f]{16}$`)

func postWorkoutPlan(t *testing.T, s *stack, client auth.Client, plan workoutPlanBody) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(plan)
	if err != nil {
		t.Fatalf("marshal plan: %v", err)
	}
	return s.serve(s.newRequest(t, client, http.MethodPost, "/api/workout-plans", "",
		body, "application/json"))
}

func decodeWorkoutPlan(t *testing.T, rec *httptest.ResponseRecorder) workoutPlanBody {
	t.Helper()
	var plan workoutPlanBody
	if err := json.Unmarshal(rec.Body.Bytes(), &plan); err != nil {
		t.Fatalf("decode plan %q: %v", rec.Body.String(), err)
	}
	return plan
}

func listWorkoutPlans(t *testing.T, s *stack, client auth.Client) workoutPlansBody {
	t.Helper()
	rec := s.get(t, client, "/api/workout-plans", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET workout-plans status = %d: %s", rec.Code, rec.Body.String())
	}
	var body workoutPlansBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode plans %q: %v", rec.Body.String(), err)
	}
	if body.Plans == nil {
		t.Fatalf("plans is null, want []: %s", rec.Body.String())
	}
	return body
}

func TestWorkoutPlansEmptyCreateAndNewestFirst(t *testing.T) {
	s := newStack(t)

	empty := listWorkoutPlans(t, s, dashboardClient)
	if len(empty.Plans) != 0 {
		t.Fatalf("empty plans = %+v, want []", empty.Plans)
	}

	firstInput := workoutPlanBody{
		Name: "Six 400 m repeats", Reps: 6, RepDistanceM: new(400), RestSec: 90, SportID: "run",
	}
	res := postWorkoutPlan(t, s, appClient, firstInput)
	if res.Code != http.StatusOK {
		t.Fatalf("POST status = %d: %s", res.Code, res.Body.String())
	}
	first := decodeWorkoutPlan(t, res)
	if !workoutPlanIDPattern.MatchString(first.ID) {
		t.Fatalf("id = %q, want wp_ plus 16 hex", first.ID)
	}
	if first.Name != firstInput.Name || first.Reps != 6 || first.RepDistanceM == nil ||
		*first.RepDistanceM != 400 || first.RepSec != nil || first.RestSec != 90 || first.SportID != "run" {
		t.Fatalf("stored plan = %+v", first)
	}

	listed := listWorkoutPlans(t, s, dashboardClient)
	if len(listed.Plans) != 1 || listed.Plans[0].ID != first.ID {
		t.Fatalf("listed plans = %+v, want first plan only", listed.Plans)
	}

	secondInput := workoutPlanBody{
		Name: "Hill reps", Reps: 8, RepDistanceM: new(200), RestSec: 120, SportID: "run",
	}
	res = postWorkoutPlan(t, s, appClient, secondInput)
	if res.Code != http.StatusOK {
		t.Fatalf("second POST status = %d: %s", res.Code, res.Body.String())
	}
	second := decodeWorkoutPlan(t, res)

	listed = listWorkoutPlans(t, s, appClient)
	if len(listed.Plans) != 2 || listed.Plans[0].ID != second.ID || listed.Plans[1].ID != first.ID {
		t.Fatalf("plans order = %+v, want newest first %s then %s", listed.Plans, second.ID, first.ID)
	}
}

func TestWorkoutPlansRejectInvalidFields(t *testing.T) {
	s := newStack(t)

	cases := []struct {
		name  string
		plan  workoutPlanBody
		field string
	}{
		{
			name: "both distance and time",
			plan: workoutPlanBody{Name: "Both", Reps: 4, RepDistanceM: new(400), RepSec: new(120),
				RestSec: 60, SportID: "run"},
			field: "repDistanceM",
		},
		{
			name:  "neither distance nor time",
			plan:  workoutPlanBody{Name: "Neither", Reps: 4, RestSec: 60, SportID: "run"},
			field: "repSec",
		},
		{
			name: "zero reps",
			plan: workoutPlanBody{Name: "Zero", Reps: 0, RepDistanceM: new(400),
				RestSec: 60, SportID: "run"},
			field: "reps",
		},
		{
			name: "negative rest",
			plan: workoutPlanBody{Name: "Rest", Reps: 4, RepDistanceM: new(400),
				RestSec: -1, SportID: "run"},
			field: "restSec",
		},
		{
			name: "empty name",
			plan: workoutPlanBody{Name: "", Reps: 4, RepDistanceM: new(400),
				RestSec: 60, SportID: "run"},
			field: "name",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := postWorkoutPlan(t, s, appClient, tc.plan)
			if res.Code != http.StatusBadRequest {
				t.Fatalf("status = %d: %s", res.Code, res.Body.String())
			}
			var envelope struct {
				Error struct {
					Code    string `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal(res.Body.Bytes(), &envelope); err != nil {
				t.Fatalf("decode error %q: %v", res.Body.String(), err)
			}
			if envelope.Error.Code != "invalid_workout_plan" {
				t.Fatalf("code = %q, want invalid_workout_plan", envelope.Error.Code)
			}
			if !strings.Contains(envelope.Error.Message, tc.field) {
				t.Fatalf("message = %q, want field %q", envelope.Error.Message, tc.field)
			}
		})
	}
	if n := s.count(t, "workout_plans"); n != 0 {
		t.Fatalf("workout_plans rows = %d after rejected creates, want 0", n)
	}
}

func TestWorkoutPlansDedupeLimitAndWebWrite(t *testing.T) {
	s := newStack(t)

	planA := workoutPlanBody{
		Name: "A", Reps: 6, RepDistanceM: new(400), RestSec: 90, SportID: "run",
	}
	res := postWorkoutPlan(t, s, dashboardClient, planA)
	if res.Code != http.StatusForbidden || errorCode(t, res) != "forbidden" {
		t.Fatalf("web POST status = %d body = %s, want 403 forbidden", res.Code, res.Body.String())
	}

	res = postWorkoutPlan(t, s, appClient, planA)
	if res.Code != http.StatusOK {
		t.Fatalf("first POST status = %d: %s", res.Code, res.Body.String())
	}
	first := decodeWorkoutPlan(t, res)
	res = postWorkoutPlan(t, s, appClient, planA)
	if res.Code != http.StatusOK {
		t.Fatalf("duplicate POST status = %d: %s", res.Code, res.Body.String())
	}
	duplicate := decodeWorkoutPlan(t, res)
	if duplicate.ID != first.ID {
		t.Fatalf("duplicate id = %q, want %q", duplicate.ID, first.ID)
	}
	if n := s.count(t, "workout_plans"); n != 1 {
		t.Fatalf("workout_plans rows = %d after duplicate, want 1", n)
	}

	for i := 1; i < 10; i++ {
		plan := workoutPlanBody{
			Name: fmt.Sprintf("Plan %d", i), Reps: i + 1, RepDistanceM: new(400),
			RestSec: 60, SportID: "run",
		}
		res = postWorkoutPlan(t, s, appClient, plan)
		if res.Code != http.StatusOK {
			t.Fatalf("plan %d status = %d: %s", i, res.Code, res.Body.String())
		}
	}
	if n := s.count(t, "workout_plans"); n != 10 {
		t.Fatalf("workout_plans rows = %d after ten distinct plans, want 10", n)
	}

	eleventh := workoutPlanBody{
		Name: "Eleventh", Reps: 5, RepSec: new(60), RestSec: 30, SportID: "run",
	}
	res = postWorkoutPlan(t, s, appClient, eleventh)
	if res.Code != http.StatusUnprocessableEntity || errorCode(t, res) != "workout_plan_limit" {
		t.Fatalf("eleventh POST status = %d body = %s, want 422 workout_plan_limit", res.Code, res.Body.String())
	}
	if n := s.count(t, "workout_plans"); n != 10 {
		t.Fatalf("workout_plans rows = %d after limit refusal, want 10", n)
	}

	res = postWorkoutPlan(t, s, appClient, planA)
	if res.Code != http.StatusOK {
		t.Fatalf("duplicate at limit status = %d: %s", res.Code, res.Body.String())
	}
	if retried := decodeWorkoutPlan(t, res); retried.ID != first.ID {
		t.Fatalf("duplicate at limit id = %q, want %q", retried.ID, first.ID)
	}
	if n := s.count(t, "workout_plans"); n != 10 {
		t.Fatalf("workout_plans rows = %d after duplicate at limit, want 10", n)
	}
}

func TestWorkoutPlansWrongMethod(t *testing.T) {
	s := newStack(t)
	rec := s.serve(s.newRequest(t, appClient, http.MethodPut, "/api/workout-plans", "", nil, ""))
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, POST" ||
		errorCode(t, rec) != "method_not_allowed" {
		t.Fatalf("PUT workout-plans = %d Allow %q body %s",
			rec.Code, rec.Header().Get("Allow"), rec.Body.String())
	}
}
