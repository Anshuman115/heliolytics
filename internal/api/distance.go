package api

import (
	"net/http"

	"github.com/Anshuman115/heliolytics/internal/distance"
	"github.com/Anshuman115/heliolytics/internal/middleware"
)

type distanceResponse struct {
	DayKey   string           `json:"dayKey"`
	TotalM   *float64         `json:"totalM"`
	Hourly   []distance.Hour  `json:"hourly"`
	RouteIDs []string         `json:"routeIds"`
	Totals30 []distance.Total `json:"totals30"`
}

func (h *metricsHandler) distance(w http.ResponseWriter, r *http.Request) {
	day, failure := optionalDay(r, h.now())
	if failure != nil {
		middleware.WriteError(w, failure)
		return
	}
	from := day.AddDate(0, 0, -(distance.TotalsDays - 1))
	minutes, err := h.st.ListDistanceMinutes(r.Context(), from, day)
	if err != nil {
		writeStoreFailure(w, "distance", err, "")
		return
	}
	workouts, err := h.st.ListDistanceWorkouts(r.Context(), from, day.AddDate(0, 0, 1))
	if err != nil {
		writeStoreFailure(w, "distance", err, "")
		return
	}
	computed := distance.Compute(day, minutes, workouts)
	writeJSON(w, http.StatusOK, distanceResponse{
		DayKey:   computed.DayKey,
		TotalM:   computed.TotalM,
		Hourly:   computed.Hourly,
		RouteIDs: computed.RouteIDs,
		Totals30: computed.Totals30,
	})
}
