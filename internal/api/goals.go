package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/store"
)

const maxGoalsBody int64 = 4 << 10

type goalsHandler struct {
	st  *store.Store
	now func() time.Time
}

type goalsResponse struct {
	health.Goals[*int32]
	Limits    health.Goals[health.GoalLimit] `json:"limits"`
	Suggested *health.Goals[*int32]          `json:"suggested"`
}

func (h *goalsHandler) get(w http.ResponseWriter, r *http.Request) {
	targets, err := h.st.GetGoals(r.Context())
	if err != nil {
		writeStoreFailure(w, "/api/goals", err, "")
		return
	}
	suggested, err := h.st.GoalSuggestions(r.Context(), h.now())
	if err != nil {
		writeStoreFailure(w, "/api/goals", err, "")
		return
	}
	out := goalsResponse{Limits: health.GoalLimits(), Suggested: suggested}
	if targets != nil {
		out.Goals = health.Goals[*int32]{
			Steps: &targets.Steps, SleepMin: &targets.SleepMin, ActiveHours: &targets.ActiveHours,
			WorkoutsPerWeek: &targets.WorkoutsPerWeek, ActiveKcal: &targets.ActiveKcal,
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func prepareGoals(_ *http.Request, body []byte) (any, error) {
	fields, failure := strictObject(body)
	if failure != nil {
		return nil, failure
	}
	var targets health.Goals[int32]
	limits := health.GoalLimits()
	controls := [...]struct {
		name  string
		value *int32
		limit health.GoalLimit
	}{
		{"steps", &targets.Steps, limits.Steps},
		{"sleepMin", &targets.SleepMin, limits.SleepMin},
		{"activeHours", &targets.ActiveHours, limits.ActiveHours},
		{"workoutsPerWeek", &targets.WorkoutsPerWeek, limits.WorkoutsPerWeek},
		{"activeKcal", &targets.ActiveKcal, limits.ActiveKcal},
	}
	for _, control := range controls {
		limit := control.limit
		if err := json.Unmarshal(fields[control.name], control.value); err != nil || !limit.Allows(*control.value) {
			return nil, &middleware.Error{
				Status: http.StatusUnprocessableEntity,
				Code:   middleware.CodeGoalOutOfRange,
				Message: fmt.Sprintf("%s must be an integer from %d to %d in increments of %d",
					control.name, limit.Min, limit.Max, limit.Step),
			}
		}
	}
	if len(fields) != len(controls) {
		return nil, middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidBody)
	}
	return targets, nil
}

func (h *goalsHandler) put(w http.ResponseWriter, r *http.Request) {
	targets := middleware.Payload(r).(health.Goals[int32])
	if err := h.st.PutGoals(r.Context(), targets); err != nil {
		writeStoreFailure(w, "/api/goals", err, "")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
