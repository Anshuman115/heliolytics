package api

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/store"
)

const (
	maxWorkoutPlanBody int64 = 1 << 10
	workoutPlanIDBytes       = 8
)

type workoutPlansHandler struct {
	st  *store.Store
	now func() time.Time
}

type workoutPlanPayload struct {
	name         string
	reps         int
	repDistanceM *int
	repSec       *int
	restSec      int
	sportID      string
}

type workoutPlanResponse struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Reps         int    `json:"reps"`
	RepDistanceM *int   `json:"repDistanceM"`
	RepSec       *int   `json:"repSec"`
	RestSec      int    `json:"restSec"`
	SportID      string `json:"sportId"`
}

type workoutPlansResponse struct {
	Plans []workoutPlanResponse `json:"plans"`
}

func invalidWorkoutPlan(message string) *middleware.Error {
	return &middleware.Error{
		Status:  http.StatusBadRequest,
		Code:    middleware.CodeInvalidWorkoutPlan,
		Message: message,
	}
}

func prepareWorkoutPlan(_ *http.Request, body []byte) (any, error) {
	fields, failure := strictObject(body)
	if failure != nil {
		return nil, failure
	}
	for key := range fields {
		switch key {
		case "id", "name", "reps", "repDistanceM", "repSec", "restSec", "sportId":
		default:
			return nil, invalidWorkoutPlan("unknown field")
		}
	}
	rawID, ok := fields["id"]
	if !ok {
		return nil, invalidWorkoutPlan("id is required")
	}
	if _, ok := decodeString(rawID); !ok {
		return nil, invalidWorkoutPlan("id must be a string")
	}
	rawName, ok := fields["name"]
	if !ok {
		return nil, invalidWorkoutPlan("name is required")
	}
	name, ok := decodeNullableString(rawName)
	if !ok || name == nil {
		return nil, invalidWorkoutPlan("name must be a non-empty string")
	}
	if strings.TrimSpace(*name) == "" {
		return nil, invalidWorkoutPlan("name must not be empty")
	}
	reps, failure := decodeWorkoutPlanInt(fields, "reps", false, 1)
	if failure != nil {
		return nil, failure
	}
	restSec, failure := decodeWorkoutPlanInt(fields, "restSec", false, 0)
	if failure != nil {
		return nil, failure
	}
	repDistanceM, failure := decodeWorkoutPlanInt(fields, "repDistanceM", true, math.MinInt32)
	if failure != nil {
		return nil, failure
	}
	repSec, failure := decodeWorkoutPlanInt(fields, "repSec", true, math.MinInt32)
	if failure != nil {
		return nil, failure
	}
	rawSport, ok := fields["sportId"]
	if !ok {
		return nil, invalidWorkoutPlan("sportId is required")
	}
	sportID, ok := decodeNullableString(rawSport)
	if !ok || sportID == nil {
		return nil, invalidWorkoutPlan("sportId must be a string")
	}
	if (repDistanceM == nil) == (repSec == nil) {
		return nil, invalidWorkoutPlan("exactly one of repDistanceM and repSec must be set")
	}
	return workoutPlanPayload{
		name:         *name,
		reps:         *reps,
		repDistanceM: repDistanceM,
		repSec:       repSec,
		restSec:      *restSec,
		sportID:      *sportID,
	}, nil
}

func decodeWorkoutPlanInt(fields map[string]json.RawMessage, name string, nullable bool, min int) (*int, *middleware.Error) {
	raw, ok := fields[name]
	if !ok {
		if nullable {
			return nil, nil
		}
		return nil, invalidWorkoutPlan(name + " is required")
	}
	number, ok := decodeNullableNumber(raw)
	if !ok {
		return nil, invalidWorkoutPlan(name + " must be an integer")
	}
	if number == nil {
		if nullable {
			return nil, nil
		}
		return nil, invalidWorkoutPlan(name + " must be an integer")
	}
	value, err := strconv.ParseInt(number.String(), 10, 64)
	if err != nil || value < math.MinInt32 || value > math.MaxInt32 || value < int64(min) {
		switch {
		case !nullable && min == 1:
			return nil, invalidWorkoutPlan(name + " must be a positive integer")
		case !nullable && min == 0:
			return nil, invalidWorkoutPlan(name + " must be a non-negative integer")
		default:
			return nil, invalidWorkoutPlan(name + " must be an integer")
		}
	}
	return new(int(value)), nil
}

func newWorkoutPlanID() (string, error) {
	raw := make([]byte, workoutPlanIDBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return "wp_" + hex.EncodeToString(raw), nil
}

func workoutPlanResponseOf(plan store.WorkoutPlan) workoutPlanResponse {
	return workoutPlanResponse{
		ID:           plan.ID,
		Name:         plan.Name,
		Reps:         plan.Reps,
		RepDistanceM: plan.RepDistanceM,
		RepSec:       plan.RepSec,
		RestSec:      plan.RestSec,
		SportID:      plan.SportID,
	}
}

func (h *workoutPlansHandler) get(w http.ResponseWriter, r *http.Request) {
	plans, err := h.st.ListWorkoutPlans(r.Context())
	if err != nil {
		writeStoreFailure(w, "/api/workout-plans", err, "")
		return
	}
	out := workoutPlansResponse{Plans: make([]workoutPlanResponse, 0, len(plans))}
	for _, plan := range plans {
		out.Plans = append(out.Plans, workoutPlanResponseOf(plan))
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *workoutPlansHandler) post(w http.ResponseWriter, r *http.Request) {
	payload := middleware.Payload(r).(workoutPlanPayload)
	id, err := newWorkoutPlanID()
	if err != nil {
		writeStoreFailure(w, "/api/workout-plans", err, "")
		return
	}
	stored, err := h.st.CreateWorkoutPlan(r.Context(), store.WorkoutPlan{
		ID:           id,
		Name:         payload.name,
		Reps:         payload.reps,
		RepDistanceM: payload.repDistanceM,
		RepSec:       payload.repSec,
		RestSec:      payload.restSec,
		SportID:      payload.sportID,
		CreatedAt:    h.now().UTC(),
	})
	if err != nil {
		if errors.Is(err, store.ErrWorkoutPlanLimit) {
			middleware.WriteCode(w, http.StatusUnprocessableEntity, middleware.CodeWorkoutPlanLimit)
			return
		}
		var invalidRow *store.InvalidRowError
		if errors.As(err, &invalidRow) {
			middleware.WriteCode(w, http.StatusBadRequest, middleware.CodeInvalidWorkoutPlan)
			return
		}
		writeStoreFailure(w, "/api/workout-plans", err, "")
		return
	}
	writeJSON(w, http.StatusOK, workoutPlanResponseOf(*stored))
}
