package api

import (
	"net/http"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/steps"
	"github.com/Anshuman115/heliolytics/internal/store"
)

const stepsHistoryDays = steps.HistoryDays

type stepsHandler struct {
	st  *store.Store
	now func() time.Time
}

type stepsDayTotal struct {
	DayKey         string      `json:"dayKey"`
	Steps          int         `json:"steps"`
	Classification *steps.Band `json:"classification,omitempty"`
}

type stepsDayResponse struct {
	DayKey     string          `json:"dayKey"`
	Hourly     []int           `json:"hourly"`
	Goal       *int            `json:"goal"`
	GoalMetAt  *string         `json:"goalMetAt"`
	UsualByNow *int            `json:"usualByNow"`
	Totals30   []stepsDayTotal `json:"totals30"`
	AsOfAt     *string         `json:"asOfAt"`
}

func (h *stepsHandler) get(w http.ResponseWriter, r *http.Request) {
	day, failure := h.dayParam(r)
	if failure != nil {
		middleware.WriteError(w, failure)
		return
	}
	now := h.now()
	from := day.AddDate(0, 0, -stepsHistoryDays)
	to := day.AddDate(0, 0, 1)
	if to.After(now) {
		to = now.Add(time.Minute)
	}
	samples, err := h.st.ListStepMinutes(r.Context(), from, to)
	if err != nil {
		writeStoreFailure(w, "steps", err, "")
		return
	}
	goals, err := h.st.GetGoals(r.Context())
	if err != nil {
		writeStoreFailure(w, "steps", err, "")
		return
	}
	var goal *int
	if goals != nil {
		goal = new(int(goals.Steps))
	}
	computed := steps.Compute(day, samples, goal, now)
	writeJSON(w, http.StatusOK, stepsResponseOf(computed))
}

// dayParam reads the optional single date, once, defaulting to today IST.
func (h *stepsHandler) dayParam(r *http.Request) (time.Time, *middleware.Error) {
	query := r.URL.Query()
	if !query.Has("date") {
		return health.DayOf(h.now()), nil
	}
	if len(query["date"]) != 1 {
		return time.Time{}, middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidDate)
	}
	day, err := health.ParseDay(query.Get("date"))
	if err != nil {
		return time.Time{}, middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidDate)
	}
	return day, nil
}

func stepsResponseOf(day steps.Day) stepsDayResponse {
	out := stepsDayResponse{
		DayKey:     day.DayKey,
		Hourly:     day.Hourly,
		Goal:       day.Goal,
		GoalMetAt:  formatOptional(day.GoalMetAt),
		UsualByNow: day.UsualByNow,
		Totals30:   make([]stepsDayTotal, 0, len(day.Totals30)),
		AsOfAt:     formatOptional(day.AsOfAt),
	}
	if out.Hourly == nil {
		out.Hourly = []int{}
	}
	for _, total := range day.Totals30 {
		out.Totals30 = append(out.Totals30, stepsDayTotal{
			DayKey: total.DayKey, Steps: total.Steps, Classification: total.Band,
		})
	}
	return out
}
