package api

import (
	"context"
	"net/http"
	"time"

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
	out, err := h.recoveryTimeDay(r.Context(), day, now)
	if err != nil {
		writeStoreFailure(w, "recovery-time", err, "")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *metricsHandler) recoveryTimeDay(ctx context.Context, day, now time.Time) (recoveryTimeResponse, error) {
	inputs, err := h.st.ListRecoveryInputs(ctx, day)
	if err != nil {
		return recoveryTimeResponse{}, err
	}
	computed := recovery.Compute(day, now, inputs.Effects, inputs.Workouts)
	return recoveryTimeResponse{
		DayKey:      computed.DayKey,
		HoursLeft:   computed.HoursLeft,
		ReadyAt:     formatOptional(computed.ReadyAt),
		WorkoutID:   computed.WorkoutID,
		Recovered:   computed.Recovered,
		WindowHours: computed.WindowHours,
	}, nil
}
