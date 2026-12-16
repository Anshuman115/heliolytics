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
	date, hasDate, failure := singleParam(query, "date")
	if failure == nil && hasDate && (query.Has("from") || query.Has("to")) {
		failure = invalidDate()
	}
	var day time.Time
	if failure == nil && hasDate {
		day, failure = parseDay(date)
	}
	if failure != nil {
		middleware.WriteError(w, failure)
		return
	}
	if hasDate {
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
	days, err := h.wearDays(r, from, to)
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
	byDay := make(map[int64][]health.WearMinute)
	for _, minute := range minutes {
		key := health.DayOf(minute.At).Unix()
		byDay[key] = append(byDay[key], minute)
	}
	count := daysInclusive(from, to)
	out := make([]wearDay, 0, count)
	for offset := range count {
		day := from.AddDate(0, 0, offset)
		computed := wear.Compute(day, byDay[day.Unix()])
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
