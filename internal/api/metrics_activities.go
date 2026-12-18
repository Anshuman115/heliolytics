package api

import (
	"net/http"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/store"
)

type activity struct {
	ID          string   `json:"id"`
	Kind        string   `json:"kind"`
	DayKey      string   `json:"dayKey"`
	StartedAt   string   `json:"startedAt"`
	EndedAt     string   `json:"endedAt"`
	DurationSec int      `json:"durationSec"`
	SportType   int      `json:"sportType"`
	SportName   string   `json:"sportName"`
	SportID     *string  `json:"sportId,omitempty"`
	Calories    *int     `json:"calories"`
	AvgHr       *int     `json:"avgHr"`
	MaxHr       *int     `json:"maxHr"`
	MinHr       *int     `json:"minHr"`
	Steps       *int     `json:"steps"`
	DistanceM   *float64 `json:"distanceM,omitempty"`
	Sets        *int     `json:"sets,omitempty"`
	HasDetail   bool     `json:"hasDetail"`
}

type activitiesResponse struct {
	Activities []activity `json:"activities"`
}

func (h *metricsHandler) activities(w http.ResponseWriter, r *http.Request) {
	from, to, failure := h.rangeBounds(r, maxDailyRangeDays)
	if failure != nil {
		middleware.WriteError(w, failure)
		return
	}
	rows, err := h.st.ListActivities(r.Context(), formatDay(from), formatDay(to))
	if err != nil {
		writeStoreFailure(w, "activities", err, "")
		return
	}
	out := make([]activity, 0, len(rows))
	for _, row := range rows {
		out = append(out, activityOf(row))
	}
	writeJSON(w, http.StatusOK, activitiesResponse{Activities: out})
}

func activityOf(metric store.ActivityMetric) activity {
	sportName := metric.Row.SportName
	if metric.Row.Kind == health.KindWorkout && metric.SportID == nil {
		sportName = health.SportName(metric.Row.SportType)
	}
	return activity{
		ID:          metric.ID,
		Kind:        metric.Row.Kind,
		DayKey:      metric.DayKey,
		StartedAt:   formatInstant(metric.Row.StartedAt),
		EndedAt:     formatInstant(metric.Row.EndedAt),
		DurationSec: metric.DurationSec,
		SportType:   metric.Row.SportType,
		SportName:   sportName,
		SportID:     metric.SportID,
		Calories:    metric.Row.Calories,
		AvgHr:       metric.Row.AvgHR,
		MaxHr:       metric.Row.MaxHR,
		MinHr:       metric.Row.MinHR,
		Steps:       metric.Row.Steps,
		DistanceM:   metric.DistanceM,
		Sets:        metric.Sets,
		HasDetail:   metric.Row.HasDetail,
	}
}
