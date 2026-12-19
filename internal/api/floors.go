package api

import (
	"net/http"

	"github.com/Anshuman115/heliolytics/internal/floors"
	"github.com/Anshuman115/heliolytics/internal/middleware"
)

type floorsResponse struct {
	DayKey    string         `json:"dayKey"`
	Total     *int           `json:"total"`
	Goal      int            `json:"goal"`
	GoalMetAt *string        `json:"goalMetAt"`
	AsOfAt    *string        `json:"asOfAt"`
	Hourly    []floors.Hour  `json:"hourly"`
	Totals30  []floors.Total `json:"totals30"`
}

func (h *metricsHandler) floors(w http.ResponseWriter, r *http.Request) {
	day, failure := optionalDay(r, h.now())
	if failure != nil {
		middleware.WriteError(w, failure)
		return
	}
	minutes, err := h.st.ListFloorMinutes(r.Context(), day)
	if err != nil {
		writeStoreFailure(w, "floors", err, "")
		return
	}
	daily, err := h.st.ListFloorDayTotals(r.Context(), day.AddDate(0, 0, -(floors.TotalsDays-1)), day)
	if err != nil {
		writeStoreFailure(w, "floors", err, "")
		return
	}
	computed := floors.Compute(day, minutes, daily)
	writeJSON(w, http.StatusOK, floorsResponse{
		DayKey:    computed.DayKey,
		Total:     computed.Total,
		Goal:      computed.Goal,
		GoalMetAt: formatOptional(computed.GoalMetAt),
		AsOfAt:    formatOptional(computed.AsOfAt),
		Hourly:    computed.Hourly,
		Totals30:  computed.Totals30,
	})
}
