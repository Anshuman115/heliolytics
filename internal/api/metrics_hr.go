package api

import (
	"net/http"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/store"
)

type compactDaysResponse struct {
	Days []store.CompactDay `json:"days"`
}

func (h *metricsHandler) hr(w http.ResponseWriter, r *http.Request) {
	from, to, failure := h.rangeBounds(r, maxSampleRangeDays)
	if failure != nil {
		middleware.WriteError(w, failure)
		return
	}
	detailFrom, detailTo, hasDetail, failure := h.detailBounds(r, from, to)
	if failure != nil {
		middleware.WriteError(w, failure)
		return
	}
	days, err := h.st.ListHeartRateSamplesCompact(r.Context(), from, to)
	if err != nil {
		writeStoreFailure(w, "hr", err, "")
		return
	}
	for i := range days {
		normalizeCompact(&days[i])
	}
	if from != to {
		writeJSON(w, http.StatusOK, hrResponse{Days: days})
		return
	}
	day, err := health.ParseDay(from)
	if err != nil {
		writeStoreFailure(w, "hr", err, "")
		return
	}
	out, err := h.hrDay(r, days, day, detailFrom, detailTo, hasDetail)
	if err != nil {
		writeStoreFailure(w, "hr", err, "")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// hrDay adds the single-day fields to the compact days of one IST day.
func (h *metricsHandler) hrDay(r *http.Request, days []store.CompactDay,
	day, detailFrom, detailTo time.Time, hasDetail bool) (hrResponse, error) {
	dayEnd := day.AddDate(0, 0, 1)
	latest, err := h.st.LatestHeartRate(r.Context(), day, dayEnd)
	if err != nil {
		return hrResponse{}, err
	}
	minutes, err := h.st.ListIntensityHeartRate(r.Context(), day, dayEnd)
	if err != nil {
		return hrResponse{}, err
	}
	spots, err := h.st.ListHRSpots(r.Context(), day, dayEnd)
	if err != nil {
		return hrResponse{}, err
	}
	served := hrSpots(spots)
	out := hrResponse{
		Days:          days,
		Latest:        latestReading(latest, minutes),
		MinuteSummary: summarizeMinutes(minutes),
		SpotReadings:  &served,
	}
	if hasDetail {
		rows, err := h.st.ListHeartRateDetail(r.Context(), detailFrom, detailTo)
		if err != nil {
			return hrResponse{}, err
		}
		points := selectHRPoints(rows)
		maxBPM, minBPM := windowExtremes(points)
		out.SecondBySecond = &hrSecondBySecond{
			From: formatInstant(detailFrom), To: formatInstant(detailTo),
			MaxBPM: maxBPM, MinBPM: minBPM, Points: points,
		}
	}
	return out, nil
}
