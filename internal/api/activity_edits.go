package api

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/ingest"
	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/store"
)

const (
	maxActivityEditBody  int64 = 1 << 10
	manualWorkoutIDBytes       = 8
)

type activityEditPayload struct {
	start time.Time
	end   time.Time
}

type manualWorkoutPayload struct {
	dayKey  string
	start   time.Time
	end     time.Time
	sportID string
}

type workoutSuggestionResponse struct {
	ID      string  `json:"id"`
	Start   string  `json:"start"`
	End     string  `json:"end"`
	SportID *string `json:"sportId"`
}

type workoutSuggestionsResponse struct {
	Suggestions []workoutSuggestionResponse `json:"suggestions"`
}

func invalidActivityBody(message string) *middleware.Error {
	return &middleware.Error{
		Status:  http.StatusBadRequest,
		Code:    middleware.CodeInvalidBody,
		Message: message,
	}
}

func invalidActivityRange() *middleware.Error {
	return &middleware.Error{
		Status:  http.StatusBadRequest,
		Code:    middleware.CodeInvalidRange,
		Message: "start and end must lie inside the original bounds with start before end",
	}
}

func prepareActivityEdit(_ *http.Request, body []byte) (any, error) {
	fields, failure := strictObject(body)
	if failure != nil {
		return nil, failure
	}
	if len(fields) != 2 {
		return nil, middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidBody)
	}
	startRaw, okStart := fields["start"]
	endRaw, okEnd := fields["end"]
	if !okStart || !okEnd {
		return nil, middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidBody)
	}
	startText, ok := decodeString(startRaw)
	if !ok {
		return nil, middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidBody)
	}
	endText, ok := decodeString(endRaw)
	if !ok {
		return nil, middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidBody)
	}
	start, err := time.Parse(time.RFC3339, startText)
	if err != nil {
		return nil, middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidBody)
	}
	end, err := time.Parse(time.RFC3339, endText)
	if err != nil {
		return nil, middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidBody)
	}
	return activityEditPayload{
		start: start.UTC().Truncate(time.Microsecond),
		end:   end.UTC().Truncate(time.Microsecond),
	}, nil
}

func prepareManualWorkout(_ *http.Request, body []byte) (any, error) {
	fields, failure := strictObject(body)
	if failure != nil {
		return nil, failure
	}
	if len(fields) != 4 {
		return nil, invalidActivityBody("dayKey, start, end and sportId are required")
	}
	dayKeyRaw, ok := fields["dayKey"]
	if !ok {
		return nil, invalidActivityBody("dayKey is required")
	}
	dayKey, ok := decodeString(dayKeyRaw)
	if !ok {
		return nil, invalidActivityBody("dayKey must be a string")
	}
	if _, err := health.ParseDay(dayKey); err != nil {
		return nil, invalidActivityBody("dayKey must be an IST day YYYY-MM-DD")
	}
	startRaw, ok := fields["start"]
	if !ok {
		return nil, invalidActivityBody("start is required")
	}
	startText, ok := decodeString(startRaw)
	if !ok {
		return nil, invalidActivityBody("start must be an RFC 3339 instant")
	}
	start, err := time.Parse(time.RFC3339, startText)
	if err != nil {
		return nil, invalidActivityBody("start must be an RFC 3339 instant")
	}
	endRaw, ok := fields["end"]
	if !ok {
		return nil, invalidActivityBody("end is required")
	}
	endText, ok := decodeString(endRaw)
	if !ok {
		return nil, invalidActivityBody("end must be an RFC 3339 instant")
	}
	end, err := time.Parse(time.RFC3339, endText)
	if err != nil {
		return nil, invalidActivityBody("end must be an RFC 3339 instant")
	}
	sportRaw, ok := fields["sportId"]
	if !ok {
		return nil, invalidActivityBody("sportId is required")
	}
	sportID, ok := decodeString(sportRaw)
	if !ok || strings.TrimSpace(sportID) == "" {
		return nil, invalidActivityBody("sportId must be a non-empty string")
	}
	return manualWorkoutPayload{
		dayKey:  dayKey,
		start:   start.UTC().Truncate(time.Microsecond),
		end:     end.UTC().Truncate(time.Microsecond),
		sportID: sportID,
	}, nil
}

func newManualWorkoutID() (string, error) {
	raw := make([]byte, manualWorkoutIDBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return "man_" + hex.EncodeToString(raw), nil
}

func writeActivityFailure(w http.ResponseWriter, route string, err error) {
	switch {
	case errors.Is(err, store.ErrActivityNotFound):
		middleware.WriteCode(w, http.StatusNotFound, middleware.CodeNotFound)
	case errors.Is(err, store.ErrActivityInvalidRange):
		middleware.WriteError(w, invalidActivityRange())
	case errors.Is(err, store.ErrActivityNotAuto):
		middleware.WriteCode(w, http.StatusConflict, middleware.CodeActivityNotAuto)
	default:
		writeStoreFailure(w, route, err, "")
	}
}

func (h *metricsHandler) createActivity(w http.ResponseWriter, r *http.Request) {
	payload := middleware.Payload(r).(manualWorkoutPayload)
	if payload.dayKey != formatDay(health.DayOf(payload.start)) {
		middleware.WriteError(w, invalidActivityBody("dayKey must equal the IST day of start"))
		return
	}
	if !payload.start.Before(payload.end) {
		middleware.WriteError(w, invalidActivityBody("start must be before end"))
		return
	}
	now := h.now()
	if payload.end.After(now) {
		middleware.WriteError(w, invalidActivityBody("end must not be in the future"))
		return
	}
	id, err := newManualWorkoutID()
	if err != nil {
		writeStoreFailure(w, "/api/activities", err, "")
		return
	}
	stored, err := ingest.CreateManualWorkout(r.Context(), h.st, store.ManualWorkout{
		ID:        id,
		SportID:   payload.sportID,
		StartedAt: payload.start,
		EndedAt:   payload.end,
	}, now)
	if err != nil {
		writeActivityFailure(w, "/api/activities", err)
		return
	}
	writeJSON(w, http.StatusOK, activityOf(stored.Metric()))
}

func (h *metricsHandler) patchActivity(w http.ResponseWriter, r *http.Request) {
	payload := middleware.Payload(r).(activityEditPayload)
	if err := ingest.UpdateActivity(r.Context(), h.st, pathParam(r, "id"),
		payload.start, payload.end, h.now()); err != nil {
		writeActivityFailure(w, "/api/activities/{id}", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *metricsHandler) deleteActivity(w http.ResponseWriter, r *http.Request) {
	if err := ingest.DeleteActivity(r.Context(), h.st, pathParam(r, "id"), h.now()); err != nil {
		writeActivityFailure(w, "/api/activities/{id}", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *metricsHandler) restoreActivity(w http.ResponseWriter, r *http.Request) {
	if err := ingest.RestoreActivity(r.Context(), h.st, pathParam(r, "id"), h.now()); err != nil {
		writeActivityFailure(w, "/api/activities/{id}/restore", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *metricsHandler) keepActivity(w http.ResponseWriter, r *http.Request) {
	if err := ingest.KeepActivity(r.Context(), h.st, pathParam(r, "id"), h.now()); err != nil {
		writeActivityFailure(w, "/api/activities/{id}/keep", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *metricsHandler) workoutSuggestions(w http.ResponseWriter, r *http.Request) {
	suggestions, err := h.st.ListWorkoutSuggestions(r.Context(), h.now())
	if err != nil {
		writeStoreFailure(w, "/api/workout-suggestions", err, "")
		return
	}
	out := workoutSuggestionsResponse{Suggestions: make([]workoutSuggestionResponse, 0, len(suggestions))}
	for _, suggestion := range suggestions {
		out.Suggestions = append(out.Suggestions, workoutSuggestionResponse{
			ID:    suggestion.ID,
			Start: formatInstant(suggestion.Start),
			End:   formatInstant(suggestion.End),
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *metricsHandler) dismissWorkoutSuggestion(w http.ResponseWriter, r *http.Request) {
	if err := ingest.DismissWorkoutSuggestion(r.Context(), h.st, pathParam(r, "id"), h.now()); err != nil {
		writeActivityFailure(w, "/api/workout-suggestions/{id}/dismiss", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
