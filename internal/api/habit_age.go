package api

import (
	"net/http"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/middleware"
)

func (h *metricsHandler) habitAge(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	day, failure := optionalDay(r, now)
	if failure != nil {
		middleware.WriteError(w, failure)
		return
	}
	reply, err := h.st.HabitWeek(r.Context(), day, health.DayOf(now))
	if err != nil {
		writeStoreFailure(w, "habit age", err, "")
		return
	}
	writeJSON(w, http.StatusOK, reply)
}
