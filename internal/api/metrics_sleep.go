package api

import (
	"net/http"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/store"
)

// sleepStage is one stored stage boundary; end is exclusive.
type sleepStage struct {
	Start string `json:"start"`
	End   string `json:"end"`
	Type  int    `json:"type"`
}

type sleepSession struct {
	ID              string       `json:"id"`
	StartedAt       string       `json:"startedAt"`
	EndedAt         string       `json:"endedAt"`
	Score           *int         `json:"score"`
	TotalMins       int          `json:"totalMins"`
	DeepMins        int          `json:"deepMins"`
	RemMins         int          `json:"remMins"`
	LightMins       int          `json:"lightMins"`
	WakeMins        int          `json:"wakeMins"`
	StagesTruncated bool         `json:"stagesTruncated"`
	Stages          []sleepStage `json:"stages"`
}

type sleepDay struct {
	DayKey string         `json:"dayKey"`
	Main   *sleepSession  `json:"main"`
	Naps   []sleepSession `json:"naps"`
}

type sleepResponse struct {
	Days []sleepDay `json:"days"`
}

func (h *metricsHandler) sleep(w http.ResponseWriter, r *http.Request) {
	from, to, failure := h.rangeBounds(r, maxDailyRangeDays)
	if failure != nil {
		middleware.WriteError(w, failure)
		return
	}
	rows, err := h.st.ListSleep(r.Context(), formatDay(from), formatDay(to))
	if err != nil {
		writeStoreFailure(w, "sleep", err, "")
		return
	}
	byDay := make(map[string][]store.SleepMetric, len(rows))
	days := make([]string, 0, len(rows))
	for _, row := range rows {
		if _, seen := byDay[row.DayKey]; !seen {
			days = append(days, row.DayKey)
		}
		byDay[row.DayKey] = append(byDay[row.DayKey], row)
	}
	out := make([]sleepDay, 0, len(days))
	for _, day := range days {
		out = append(out, groupSleepDay(day, byDay[day]))
	}
	writeJSON(w, http.StatusOK, sleepResponse{Days: out})
}

func mainSleepMetric(metrics []store.SleepMetric) *store.SleepMetric {
	var main *store.SleepMetric
	for i := range metrics {
		metric := &metrics[i]
		if metric.Row.IsNap {
			continue
		}
		if main == nil || metric.Row.TotalMins > main.Row.TotalMins ||
			(metric.Row.TotalMins == main.Row.TotalMins && metric.Row.StartedAt.Before(main.Row.StartedAt)) {
			main = metric
		}
	}
	return main
}

// mainSleepByDay maps each sleep day to its main sleep; days with only naps
// are absent.
func mainSleepByDay(metrics []store.SleepMetric) map[string]*store.SleepMetric {
	byDay := make(map[string][]store.SleepMetric)
	for _, metric := range metrics {
		byDay[metric.DayKey] = append(byDay[metric.DayKey], metric)
	}
	out := make(map[string]*store.SleepMetric, len(byDay))
	for day, group := range byDay {
		if main := mainSleepMetric(group); main != nil {
			out[day] = main
		}
	}
	return out
}

func groupSleepDay(dayKey string, metrics []store.SleepMetric) sleepDay {
	naps := make([]store.SleepMetric, 0, len(metrics))
	for _, metric := range metrics {
		if metric.Row.IsNap {
			naps = append(naps, metric)
		}
	}
	main := mainSleepMetric(metrics)

	out := sleepDay{DayKey: dayKey, Naps: make([]sleepSession, 0, len(naps))}
	if main != nil {
		session := sleepSessionOf(main.ID, main.Row, false)
		out.Main = &session
	}
	for _, nap := range naps {
		out.Naps = append(out.Naps, sleepSessionOf(nap.ID, nap.Row, true))
	}
	return out
}

func sleepSessionOf(id string, row health.SleepRow, isNap bool) sleepSession {
	stages := make([]sleepStage, 0, len(row.Stages))
	for _, stage := range row.Stages {
		stages = append(stages, sleepStage{
			Start: formatInstant(stage.Start),
			End:   formatInstant(stage.End),
			Type:  stage.Type,
		})
	}
	session := sleepSession{
		ID:              id,
		StartedAt:       formatInstant(row.StartedAt),
		EndedAt:         formatInstant(row.EndedAt),
		Score:           row.Score,
		TotalMins:       row.TotalMins,
		DeepMins:        row.DeepMins,
		RemMins:         row.RemMins,
		LightMins:       row.LightMins,
		WakeMins:        row.WakeMins,
		StagesTruncated: row.StagesTruncated,
		Stages:          stages,
	}
	if isNap {
		session.Score = nil
	}
	return session
}
