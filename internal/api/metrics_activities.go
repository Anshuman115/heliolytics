package api

import (
	"net/http"
	"strconv"
	"time"

	autodetect "github.com/Anshuman115/heliolytics/internal/activity"
	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/store"
)

type activity struct {
	ID           string   `json:"id"`
	Kind         string   `json:"kind"`
	DayKey       string   `json:"dayKey"`
	StartedAt    string   `json:"startedAt"`
	EndedAt      string   `json:"endedAt"`
	DurationSec  int      `json:"durationSec"`
	SportType    int      `json:"sportType"`
	SportName    string   `json:"sportName"`
	SportID      *string  `json:"sportId,omitempty"`
	Calories     *int     `json:"calories"`
	AvgHr        *int     `json:"avgHr"`
	MaxHr        *int     `json:"maxHr"`
	MinHr        *int     `json:"minHr"`
	Steps        *int     `json:"steps"`
	DistanceM    *float64 `json:"distanceM,omitempty"`
	Sets         *int     `json:"sets,omitempty"`
	HasDetail    bool     `json:"hasDetail"`
	Auto         bool     `json:"auto"`
	TrainingLoad *float64 `json:"trainingLoad"`
	LoadVsUsual  *float64 `json:"loadVsUsual"`
}

type activitiesResponse struct {
	Activities []activity `json:"activities"`
}

func (h *metricsHandler) activities(w http.ResponseWriter, r *http.Request) {
	sport, sportType, failure := activityFilters(r)
	if failure != nil {
		middleware.WriteError(w, failure)
		return
	}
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
	matched := make([]store.ActivityMetric, 0, len(rows))
	for _, row := range rows {
		if matchesActivityFilters(row, sport, sportType) {
			matched = append(matched, row)
		}
	}
	var loads *activityLoads
	if len(matched) > 0 {
		profile, err := h.st.GetProfile(r.Context())
		if err != nil {
			writeStoreFailure(w, "activities", err, "")
			return
		}
		loads, err = h.newActivityLoads(r.Context(), profile,
			from.Add(-30*24*time.Hour), to.AddDate(0, 0, 1))
		if err != nil {
			writeStoreFailure(w, "activities", err, "")
			return
		}
	}
	out := make([]activity, 0, len(matched))
	for _, row := range matched {
		item := activityOf(row)
		if loads != nil {
			trainingLoad, loadUsual := loads.figures(row.ID, row.Row.StartedAt, nil)
			item.TrainingLoad = trainingLoad
			if trainingLoad != nil && loadUsual != nil && *loadUsual != 0 {
				ratio := *trainingLoad / *loadUsual
				item.LoadVsUsual = round2(&ratio)
			}
		}
		out = append(out, item)
	}
	writeJSON(w, http.StatusOK, activitiesResponse{Activities: out})
}

func activityFilters(r *http.Request) (*string, *int, *middleware.Error) {
	query := r.URL.Query()
	invalid := middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidParameter)
	var sport *string
	if query.Has("sport") {
		if len(query["sport"]) != 1 || query.Get("sport") == "" {
			return nil, nil, invalid
		}
		value := query.Get("sport")
		sport = &value
	}
	var sportType *int
	if query.Has("sportType") {
		if len(query["sportType"]) != 1 {
			return nil, nil, invalid
		}
		value, err := strconv.Atoi(query.Get("sportType"))
		if err != nil {
			return nil, nil, invalid
		}
		sportType = &value
	}
	return sport, sportType, nil
}

func matchesActivityFilters(metric store.ActivityMetric, sport *string, sportType *int) bool {
	if sport == nil && sportType == nil {
		return true
	}
	if sport != nil && metric.SportID != nil && *metric.SportID == *sport {
		return true
	}
	if sportType == nil || metric.SportID != nil {
		return false
	}
	return rowSportType(metric.Row) == *sportType
}

// rowSportType is the strap sport id, or the one of a detected label.
func rowSportType(row health.ActivityRow) int {
	if row.SportType == 0 {
		if detected, ok := autodetect.LabelSportType(row.SportName); ok {
			return detected
		}
	}
	return row.SportType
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
		Auto:        metric.Row.Kind == health.KindAuto,
	}
}
