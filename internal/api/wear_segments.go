package api

import (
	"net/http"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/wear"
)

type wearSegment struct {
	Start string     `json:"start"`
	End   string     `json:"end"`
	State wear.State `json:"state"`
}

type wearDay struct {
	DayKey       string        `json:"dayKey"`
	WornMin      *int          `json:"wornMin"`
	Partial      bool          `json:"partial"`
	ThresholdMin int           `json:"thresholdMin"`
	Segments     []wearSegment `json:"segments"`
}

type wearDaysResponse struct {
	Days []wearDay `json:"days"`
}

// wearSegments serves one day with date, or the inclusive range from and to as days
// oldest first. Without any bound it reads today, like the steps route.
func (h *metricsHandler) wearSegments(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	if query.Has("date") {
		if query.Has("from") || query.Has("to") || len(query["date"]) != 1 {
			middleware.WriteError(w, middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidDate))
			return
		}
		day, err := health.ParseDay(query.Get("date"))
		if err != nil {
			middleware.WriteError(w, middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidDate))
			return
		}
		days, err := h.wearDays(r, day, day)
		if err != nil {
			writeStoreFailure(w, "wear-segments", err, "")
			return
		}
		writeJSON(w, http.StatusOK, days[0])
		return
	}
	from, to, failure := h.rangeBounds(r, maxSampleRangeDays)
	if failure != nil {
		middleware.WriteError(w, failure)
		return
	}
	start, _ := health.ParseDay(from)
	last, _ := health.ParseDay(to)
	days, err := h.wearDays(r, start, last)
	if err != nil {
		writeStoreFailure(w, "wear-segments", err, "")
		return
	}
	writeJSON(w, http.StatusOK, wearDaysResponse{Days: days})
}

// wearDays derives each IST day of [from, to], oldest first. One read covers the
// whole range; a day without usable minutes is still returned.
func (h *metricsHandler) wearDays(r *http.Request, from, to time.Time) ([]wearDay, error) {
	minutes, err := h.st.ListWearMinutes(r.Context(), from, to.AddDate(0, 0, 1))
	if err != nil {
		return nil, err
	}
	byDay := make(map[string][]health.WearMinute)
	for _, minute := range minutes {
		key := health.DayOf(minute.At).Format(health.DateLayout)
		byDay[key] = append(byDay[key], minute)
	}
	count := int(to.Sub(from)/(24*time.Hour)) + 1
	out := make([]wearDay, 0, count)
	for offset := range count {
		day := from.AddDate(0, 0, offset)
		computed := wear.Compute(day, byDay[day.Format(health.DateLayout)])
		segments := make([]wearSegment, 0, len(computed.Segments))
		for _, segment := range computed.Segments {
			segments = append(segments, wearSegment{Start: segment.Start, End: segment.End, State: segment.State})
		}
		out = append(out, wearDay{
			DayKey: computed.DayKey, WornMin: computed.WornMin, Partial: computed.Partial,
			ThresholdMin: computed.ThresholdMin, Segments: segments,
		})
	}
	return out, nil
}
