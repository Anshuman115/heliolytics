package api

import (
	"net/http"

	"github.com/Anshuman115/heliolytics/internal/middleware"
)

type batteryPoint struct {
	At             string `json:"at"`
	Level          int    `json:"level"`
	ChargeState    *int   `json:"chargeState"`
	BatteryLifeMin *int64 `json:"batteryLifeMin"`
	ChargeTimeMin  *int   `json:"chargeTimeMin"`
}

type batteryHistoryResponse struct {
	Points           []batteryPoint `json:"points"`
	DrainPerDayPct   *float64       `json:"drainPerDayPct"`
	Charges14        *int           `json:"charges14"`
	LastFullChargeAt *string        `json:"lastFullChargeAt"`
}

func (h *metricsHandler) batteryHistory(w http.ResponseWriter, r *http.Request) {
	from, to, failure := h.rangeBounds(r, maxDailyRangeDays)
	if failure != nil {
		middleware.WriteError(w, failure)
		return
	}
	history, err := h.st.BatteryHistory(r.Context(), formatDay(from), formatDay(to))
	if err != nil {
		writeStoreFailure(w, "battery-history", err, "")
		return
	}
	out := batteryHistoryResponse{
		Points: make([]batteryPoint, 0, len(history.Points)), DrainPerDayPct: history.DrainPerDayPct,
		Charges14: history.Charges14, LastFullChargeAt: formatOptional(history.LastFullChargeAt),
	}
	for _, point := range history.Points {
		out.Points = append(out.Points, batteryPoint{
			At: formatInstant(point.At), Level: point.Level, ChargeState: point.ChargeState,
			BatteryLifeMin: point.BatteryLifeMin, ChargeTimeMin: point.ChargeTimeMin,
		})
	}
	writeJSON(w, http.StatusOK, out)
}
