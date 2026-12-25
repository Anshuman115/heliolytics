package api

import (
	"context"
	"net/http"
	"time"

	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/steps"
	"github.com/Anshuman115/heliolytics/internal/store"
)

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
	day, failure := optionalDay(r, h.now())
	if failure != nil {
		middleware.WriteError(w, failure)
		return
	}
	out, err := h.forDay(r.Context(), day)
	if err != nil {
		writeStoreFailure(w, "steps", err, "")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *stepsHandler) forDay(ctx context.Context, day time.Time) (stepsDayResponse, error) {
	now := h.now()
	from := day.AddDate(0, 0, -steps.HistoryDays)
	to := day.AddDate(0, 0, 1)
	if to.After(now) {
		to = now.Add(time.Minute)
	}
	samples, err := h.st.ListStepMinutes(ctx, from, to)
	if err != nil {
		return stepsDayResponse{}, err
	}
	goals, err := h.st.GetGoals(ctx)
	if err != nil {
		return stepsDayResponse{}, err
	}
	var goal *int
	if goals != nil {
		goal = new(int(goals.Steps))
	}
	computed := steps.Compute(day, samples, goal, now)
	return stepsResponseOf(computed), nil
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
