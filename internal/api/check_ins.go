package api

import (
	"net/http"
	"strconv"
	"time"

	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/store"
)

const maxCheckInBody int64 = 1 << 10

type checkInsHandler struct {
	st  *store.Store
	now func() time.Time
}

type checkInResponse struct {
	DayKey     string  `json:"dayKey"`
	Score      *int    `json:"score,omitempty"`
	AnsweredAt *string `json:"answeredAt,omitempty"`
}

type checkInPayload struct {
	day   time.Time
	score int
}

func prepareCheckIn(r *http.Request, body []byte) (any, error) {
	day, failure := parseDay(pathParam(r, "date"))
	if failure != nil {
		return nil, failure
	}
	invalid := middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidBody)
	fields, failure := strictObject(body)
	if failure != nil {
		return nil, failure
	}
	if len(fields) != 1 {
		return nil, invalid
	}
	raw, ok := fields["score"]
	if !ok {
		return nil, invalid
	}
	number, ok := decodeNullableNumber(raw)
	if !ok || number == nil {
		return nil, invalid
	}
	score, err := strconv.ParseInt(number.String(), 10, 64)
	if err != nil || score < 1 || score > 5 {
		return nil, invalid
	}
	return checkInPayload{day: day, score: int(score)}, nil
}

func (h *checkInsHandler) get(w http.ResponseWriter, r *http.Request) {
	day, failure := optionalDay(r, h.now())
	if failure != nil {
		middleware.WriteError(w, failure)
		return
	}
	row, err := h.st.GetCheckIn(r.Context(), day)
	if err != nil {
		writeStoreFailure(w, "/api/check-ins", err, "")
		return
	}
	out := checkInResponse{DayKey: formatDay(day)}
	if row != nil {
		score := row.Score
		answeredAt := formatInstant(row.AnsweredAt)
		out.Score = &score
		out.AnsweredAt = &answeredAt
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *checkInsHandler) put(w http.ResponseWriter, r *http.Request) {
	payload := middleware.Payload(r).(checkInPayload)
	if err := h.st.PutCheckIn(r.Context(), payload.day, payload.score, h.now().UTC()); err != nil {
		writeStoreFailure(w, "/api/check-ins", err, middleware.CodeInvalidBody)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
