package api

import (
	"net/http"

	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/recovery"
)

type recoveryTimeResponse struct {
	DayKey      string  `json:"dayKey"`
	HoursLeft   *int    `json:"hoursLeft"`
	ReadyAt     *string `json:"readyAt"`
	WorkoutID   *string `json:"workoutId"`
	Recovered   *bool   `json:"recovered"`
	WindowHours *int    `json:"windowHours"`
}

func (h *metricsHandler) recoveryTime(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	day, failure := optionalDay(r, now)
	if failure != nil {
		middleware.WriteError(w, failure)
		return
	}
	inputs, err := h.st.ListRecoveryInputs(r.Context(), day)
	if err != nil {
		writeStoreFailure(w, "recovery-time", err, "")
		return
	}
	computed := recovery.Compute(day, now, inputs.Effects, inputs.Workouts)
	writeJSON(w, http.StatusOK, recoveryTimeResponse{
		DayKey:      computed.DayKey,
		HoursLeft:   computed.HoursLeft,
		ReadyAt:     formatOptional(computed.ReadyAt),
		WorkoutID:   computed.WorkoutID,
		Recovered:   computed.Recovered,
		WindowHours: computed.WindowHours,
	})
}
